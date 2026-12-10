// Home's state: entities from subscribe_states, grouped for display, with
// optimistic toggles that are confirmed by the reported state or rolled
// back after 5 s (ux.md U-5, arch §8.3).
import { SvelteMap } from 'svelte/reactivity';
import type { components } from '../api/schema';
import type { WsEvent } from '../api/ws';

type Schema = components['schemas'];
export type Area = Schema['Area'];
export type Entity = Omit<Schema['Entity'], 'attributes'> & { attributes: Record<string, unknown> };
type StateFields = Pick<
  Entity,
  'state' | 'attributes' | 'available' | 'last_changed' | 'last_updated'
>;

export const CONFIRM_MS = 5000;

/** Domains a tap toggles (U-2). */
const TOGGLES = new Set(['light', 'switch']);

export interface Tile {
  entity: Entity;
  /** The state to show: the optimistic one while a toggle is pending. */
  state: Entity['state'];
  pending: boolean;
  toggles: boolean;
}

export interface Section {
  /** 'favorites', an area id, or 'unassigned'. */
  key: string;
  /** The area name; undefined for favorites and unassigned. */
  name?: string;
  tiles: Tile[];
}

export interface Deps {
  command(entityId: string, command: string): Promise<unknown>;
  onError(code: string): void;
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
}

interface Pending {
  want: 'on' | 'off';
  timer: unknown;
}

export class HomeModel {
  private readonly entities = new SvelteMap<string, Entity>();
  private readonly pending = new SvelteMap<string, Pending>();
  loaded = $state(false);

  constructor(private readonly deps: Deps) {}

  /** Replaces everything with a subscribe_states snapshot. */
  snapshot(data: unknown): void {
    const list = (data as { entities?: Entity[] }).entities ?? [];
    this.entities.clear();
    for (const e of list) this.entities.set(e.id, e);
    for (const [id, p] of this.pending) {
      if (this.entities.get(id)?.state === p.want) this.settle(id);
    }
    this.loaded = true;
  }

  /** Applies one subscribe_states event (ws-protocol §4). */
  event(ev: WsEvent): void {
    switch (ev.type) {
      case 'state_changed': {
        const id = ev.entity_id as string;
        const e = this.entities.get(id);
        if (!e) return;
        this.entities.set(id, { ...e, ...(ev as unknown as StateFields) });
        const p = this.pending.get(id);
        if (p && (ev.state === p.want || ev.available === false)) this.settle(id);
        break;
      }
      case 'entity_added':
      case 'entity_updated': {
        const e = ev.entity as Entity;
        this.entities.set(e.id, e);
        break;
      }
      case 'entity_removed':
        this.entities.delete(ev.entity_id as string);
        this.settle(ev.entity_id as string);
        break;
    }
  }

  /** Toggles an entity optimistically; the reported state confirms it. */
  toggle(id: string): void {
    const e = this.entities.get(id);
    if (!e || !e.available || !TOGGLES.has(e.domain) || this.pending.has(id)) return;
    const want = this.shown(e) === 'on' ? 'off' : 'on';
    const timer = this.deps.setTimeout(() => {
      if (this.pending.get(id)?.timer !== timer) return;
      this.settle(id);
      this.deps.onError('not_confirmed');
    }, CONFIRM_MS);
    this.pending.set(id, { want, timer });
    this.deps.command(id, want === 'on' ? 'turn_on' : 'turn_off').catch((err: unknown) => {
      if (this.pending.get(id)?.timer !== timer) return;
      this.settle(id);
      this.deps.onError((err as { code?: string }).code ?? 'internal');
    });
  }

  private settle(id: string): void {
    const p = this.pending.get(id);
    if (!p) return;
    this.deps.clearTimeout(p.timer);
    this.pending.delete(id);
  }

  private shown(e: Entity): Entity['state'] {
    return this.pending.get(e.id)?.want ?? e.state;
  }

  /** One entity, hidden ones included. */
  get(id: string): Entity | undefined {
    return this.entities.get(id);
  }

  /** Every entity, hidden ones included. */
  list(): Entity[] {
    return [...this.entities.values()];
  }

  /** The state to show for an entity: the optimistic one while a toggle is pending. */
  tile(id: string): Tile | undefined {
    const e = this.entities.get(id);
    if (!e) return undefined;
    return {
      entity: e,
      state: this.shown(e),
      pending: this.pending.has(id),
      toggles: TOGGLES.has(e.domain),
    };
  }

  get empty(): boolean {
    return this.loaded && this.entities.size === 0;
  }

  /** Favorites first, then one section per area in order, then unassigned (U-3). */
  sections(areas: readonly Area[]): Section[] {
    const tile = (e: Entity): Tile => this.tile(e.id) as Tile;
    const byName = (a: Entity, b: Entity) => a.name.localeCompare(b.name);
    const all = [...this.entities.values()].filter((e) => !e.hidden).sort(byName);
    const out: Section[] = [];
    const push = (key: string, list: Entity[], name?: string) => {
      if (list.length > 0) out.push({ key, name, tiles: list.map(tile) });
    };
    push(
      'favorites',
      all.filter((e) => e.favorite),
      undefined,
    );
    const rest = all.filter((e) => !e.favorite);
    const known = areas.map((a) => a.id);
    for (const a of [...areas].sort((x, y) => x.order - y.order)) {
      push(
        a.id,
        rest.filter((e) => e.area_id === a.id),
        a.name,
      );
    }
    push(
      'unassigned',
      rest.filter((e) => e.area_id === null || !known.includes(e.area_id)),
    );
    return out;
  }
}
