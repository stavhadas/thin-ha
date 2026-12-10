// The Add device flow (ux.md add-device, FR-02/FR-03): open permit-join for
// 120 s, show devices as they join and are set up, and end with "Nothing
// found" if none did. Each device that is set up then gets the Name & room
// step (NameDevice.svelte).
import { SvelteMap } from 'svelte/reactivity';
import type { WsEvent } from '../api/ws';

export const PAIR_SECONDS = 120;

export type Phase = 'idle' | 'starting' | 'listening' | 'closed';
export type FoundStatus = 'setting_up' | 'ready' | 'unsupported' | 'failed';

export interface Found {
  id: string;
  status: FoundStatus;
  name?: string;
}

export interface Deps {
  permitJoin(seconds: number): Promise<unknown>;
  deviceName(id: string): Promise<string>;
  onError(code: string): void;
  now(): number;
}

export class AddModel {
  phase = $state<Phase>('idle');
  until = $state<number | null>(null);
  readonly found = new SvelteMap<string, Found>();

  constructor(private readonly deps: Deps) {}

  /** Opens permit-join. */
  async start(): Promise<void> {
    if (this.phase === 'starting' || this.phase === 'listening') return;
    this.phase = 'starting';
    this.found.clear();
    try {
      const res = (await this.deps.permitJoin(PAIR_SECONDS)) as { until?: string | null };
      this.until = res.until ? Date.parse(res.until) : this.deps.now() + PAIR_SECONDS * 1000;
      this.phase = 'listening';
    } catch (err) {
      this.phase = 'idle';
      this.deps.onError((err as { code?: string }).code ?? 'internal');
    }
  }

  /** Closes permit-join. */
  async stop(): Promise<void> {
    if (this.phase !== 'listening') return;
    this.phase = 'closed';
    this.until = null;
    await this.deps.permitJoin(0).catch(() => undefined); // it closes by itself anyway
  }

  /** Seconds left, for the countdown. */
  remaining(now: number): number {
    if (this.phase !== 'listening' || this.until === null) return 0;
    return Math.max(0, Math.ceil((this.until - now) / 1000));
  }

  /** True when listening ended and no device joined. */
  get nothingFound(): boolean {
    return this.phase === 'closed' && this.found.size === 0;
  }

  /** Applies a zigbee-topic event (ws-protocol §4). */
  event(ev: WsEvent): void {
    switch (ev.type) {
      case 'permit_join':
        if (ev.open === false && this.phase === 'listening') {
          this.phase = 'closed';
          this.until = null;
        } else if (ev.open === true && typeof ev.until === 'string' && this.phase === 'listening') {
          this.until = Date.parse(ev.until);
        }
        return;
      case 'device_joined':
        this.set(ev.device_id as string, 'setting_up');
        return;
      case 'device_interviewed': {
        const id = ev.device_id as string;
        if (ev.result === 'successful')
          this.set(id, ev.supported === false ? 'unsupported' : 'ready');
        else if (ev.result === 'failed') this.set(id, 'failed');
        else this.set(id, 'setting_up');
        return;
      }
    }
  }

  private set(id: string, status: FoundStatus): void {
    const prev = this.found.get(id);
    this.found.set(id, { id, status, name: prev?.name });
    if ((status === 'ready' || status === 'unsupported') && !prev?.name) {
      this.deps.deviceName(id).then(
        (name) => {
          const cur = this.found.get(id);
          if (cur) this.found.set(id, { ...cur, name });
        },
        () => undefined, // the tile shows a generic name
      );
    }
  }
}

/** m:ss for the countdown. */
export function clock(seconds: number): string {
  const s = seconds % 60;
  return `${String(Math.floor(seconds / 60))}:${s < 10 ? '0' : ''}${String(s)}`;
}
