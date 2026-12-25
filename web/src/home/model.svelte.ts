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
/** How long an adjusted temperature waits for the next press before it is sent. */
export const ADJUST_MS = 600;

/** Domains a tap toggles (U-2). */
const TOGGLES = new Set(['light', 'switch']);

export interface Tile {
  entity: Entity;
  /** The state to show: the optimistic one while a command is pending. */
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
  command(entityId: string, command: string, params?: Record<string, unknown>): Promise<unknown>;
  onError(code: string): void;
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
}

interface Pending {
  want: 'on' | 'off';
  timer: unknown;
}

/** One setting to change, and the reported field that confirms it. */
export interface Change {
  command: string;
  param: string;
  /** An attribute name, or 'state'. */
  field: string;
  value: string | number;
  /** Wait this long for a newer value before sending; 0 sends at once. */
  delay?: number;
}

interface Setting extends Change {
  entity: string;
  timer: unknown;
  sent: boolean;
  /** An earlier value was sent and may still arrive, so this one must be sent too. */
  replaces: boolean;
}

const reported = (e: Entity, field: string): unknown =>
  field === 'state' ? e.state : e.attributes[field];

export class HomeModel {
  private readonly entities = new SvelteMap<string, Entity>();
  private readonly pending = new SvelteMap<string, Pending>();
  /** Settings not confirmed yet, by entity and field. */
  private readonly settings = new SvelteMap<string, Setting>();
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
    for (const s of [...this.settings.values()]) this.confirm(s.entity);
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
        this.confirm(id);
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
        this.confirm(ev.entity_id as string);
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

  /**
   * Changes a setting optimistically. A newer value replaces a waiting one,
   * so quick presses add up and are sent as one command. The reported value
   * confirms it.
   */
  set(id: string, change: Change): void {
    const e = this.entities.get(id);
    if (!e?.available) return;
    const key = `${id}/${change.field}`;
    const old = this.settings.get(key);
    if (old) this.deps.clearTimeout(old.timer);
    const s: Setting = {
      ...change,
      entity: id,
      timer: null,
      sent: false,
      replaces: old !== undefined && (old.sent || old.replaces),
    };
    this.settings.set(key, s);
    if (change.delay) {
      s.timer = this.deps.setTimeout(() => {
        this.send(key, s);
      }, change.delay);
      return;
    }
    // What still waits goes first: the new mode may not take a temperature.
    for (const [k, w] of this.settings) {
      if (w.entity === id && w !== s && !w.sent) this.send(k, w);
    }
    this.send(key, s);
  }

  private send(key: string, s: Setting): void {
    const e = this.entities.get(s.entity);
    if (!e || this.settings.get(key) !== s) return;
    this.deps.clearTimeout(s.timer);
    const before = reported(e, s.field);
    if (before === s.value && !s.replaces) {
      this.settings.delete(key); // back where it was
      return;
    }
    s.sent = true;
    this.deps.command(s.entity, s.command, { [s.param]: s.value }).then(
      () => {
        if (this.settings.get(key) !== s) return;
        // From here, not from the press: a cloud device can take seconds to accept.
        s.timer = this.deps.setTimeout(() => {
          if (this.settings.get(key) !== s) return;
          this.settings.delete(key);
          // A device may round to a value it offers; that is an answer too.
          const now = this.entities.get(s.entity);
          if (now && reported(now, s.field) === before) this.deps.onError('not_confirmed');
        }, CONFIRM_MS);
      },
      (err: unknown) => {
        if (this.settings.get(key) !== s) return;
        this.settings.delete(key);
        this.deps.onError((err as { code?: string }).code ?? 'internal');
      },
    );
  }

  /** Drops an entity's settings that are confirmed, or can't be any more. */
  private confirm(id: string): void {
    const e = this.entities.get(id);
    for (const [key, s] of this.settings) {
      if (s.entity !== id) continue;
      if (e?.available && !(s.sent && reported(e, s.field) === s.value)) continue;
      this.deps.clearTimeout(s.timer);
      this.settings.delete(key);
    }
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

  /** The state to show for an entity: the optimistic one while a command is pending. */
  tile(id: string): Tile | undefined {
    const e = this.entities.get(id);
    if (!e) return undefined;
    let state = this.shown(e);
    let entity = e;
    let pending = this.pending.has(id);
    for (const s of this.settings.values()) {
      if (s.entity !== id) continue;
      pending = true;
      if (s.field === 'state') state = s.value;
      else entity = { ...entity, attributes: { ...entity.attributes, [s.field]: s.value } };
    }
    return {
      entity,
      state,
      pending,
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
