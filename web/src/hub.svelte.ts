// The app's shared, WebSocket-backed model (arch §8.3): entities from
// subscribe_states, devices from the device topic, areas over REST, and the
// Zigbee status. Every screen reads from one Hub, so a change made on one
// screen shows on the others without reloading.
import { SvelteMap } from 'svelte/reactivity';
import { codeOf, type Area, type Device, type ZigbeeStatus } from './api/client';
import type { WsEvent } from './api/ws';
import { HomeModel, type Entity } from './home/model.svelte';

export const TOAST_MS = 5000;

export interface HubDeps {
  request(message: Record<string, unknown>): Promise<unknown>;
  subscribe(
    message: Record<string, unknown>,
    onResult: (data: unknown) => void,
    onEvent: (ev: WsEvent) => void,
  ): () => void;
  listAreas(): Promise<Area[]>;
  listDevices(): Promise<Device[]>;
  getZigbee(): Promise<ZigbeeStatus>;
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
}

export class Hub {
  readonly home: HomeModel;
  readonly devices = new SvelteMap<string, Device>();
  areas = $state<Area[]>([]);
  zigbee = $state<{ status: string; reason?: string | null } | null>(null);
  /** The error code of the last failed action, shown as a toast for 5 s. */
  toast = $state<string | null>(null);
  private stops: (() => void)[] = [];
  private toastTimer: unknown = null;

  constructor(private readonly deps: HubDeps) {
    this.home = new HomeModel({
      command: (id, command) => deps.request({ type: 'command', entity: id, command }),
      onError: (code) => {
        this.fail(code);
      },
      setTimeout: (fn, ms) => deps.setTimeout(fn, ms),
      clearTimeout: (h) => {
        deps.clearTimeout(h);
      },
    });
  }

  start(): void {
    void this.reloadAreas();
    this.stops.push(
      this.deps.subscribe(
        { type: 'subscribe_states' },
        (data) => {
          this.home.snapshot(data);
        },
        (ev) => {
          this.home.event(ev);
        },
      ),
      this.deps.subscribe(
        { type: 'subscribe_events', topics: ['device'] },
        () => void this.reloadDevices(),
        (ev) => {
          this.deviceEvent(ev);
        },
      ),
      this.deps.subscribe(
        { type: 'subscribe_events', topics: ['zigbee'] },
        () => {
          this.deps.getZigbee().then(
            (z) => (this.zigbee = { status: z.adapter_status, reason: z.reason }),
            () => undefined,
          );
        },
        (ev) => {
          if (ev.type === 'adapter_status') {
            this.zigbee = { status: ev.status as string, reason: ev.reason as string | undefined };
          }
        },
      ),
    );
  }

  stop(): void {
    for (const stop of this.stops) stop();
    this.stops = [];
    this.deps.clearTimeout(this.toastTimer);
  }

  /** Sends a command; a failure shows a toast. Resolves true if it was accepted. */
  async command(
    entityId: string,
    command: string,
    params?: Record<string, unknown>,
  ): Promise<boolean> {
    try {
      await this.deps.request({
        type: 'command',
        entity: entityId,
        command,
        ...(params ? { params } : {}),
      });
      return true;
    } catch (err) {
      this.fail(codeOf(err));
      return false;
    }
  }

  /** Runs an API call; a failure shows a toast. Resolves the result, or undefined if it failed. */
  async run<T>(call: () => Promise<T>): Promise<T | undefined> {
    try {
      return await call();
    } catch (err) {
      this.fail(codeOf(err));
      return undefined;
    }
  }

  fail(code: string): void {
    this.toast = code;
    this.deps.clearTimeout(this.toastTimer);
    this.toastTimer = this.deps.setTimeout(() => (this.toast = null), TOAST_MS);
  }

  async reloadAreas(): Promise<void> {
    try {
      this.areas = [...(await this.deps.listAreas())].sort((a, b) => a.order - b.order);
    } catch {
      // without areas, every tile is in Unassigned
    }
  }

  async reloadDevices(): Promise<void> {
    try {
      const list = await this.deps.listDevices();
      this.devices.clear();
      for (const d of list) this.devices.set(d.id, d);
    } catch {
      // the device list stays as it was
    }
  }

  deviceEvent(ev: WsEvent): void {
    switch (ev.type) {
      case 'device_added':
      case 'device_updated': {
        const d = ev.device as Device;
        this.devices.set(d.id, d);
        return;
      }
      case 'device_removed':
        this.devices.delete(ev.device_id as string);
        return;
    }
  }

  entity(id: string): Entity | undefined {
    return this.home.get(id);
  }

  /** A device's entities, by name. */
  entitiesOf(deviceId: string): Entity[] {
    return this.home
      .list()
      .filter((e) => e.device_id === deviceId)
      .sort((a, b) => a.name.localeCompare(b.name));
  }

  areaName(id: string | null | undefined): string | undefined {
    return id ? this.areas.find((a) => a.id === id)?.name : undefined;
  }

  /** Devices by name. */
  deviceList(): Device[] {
    return [...this.devices.values()].sort((a, b) => a.name.localeCompare(b.name));
  }
}
