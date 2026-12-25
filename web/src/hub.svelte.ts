// The app's shared, WebSocket-backed model (arch §8.3): entities from
// subscribe_states, devices from the device topic, areas over REST, the
// Zigbee status, automations (refreshed by automation_run), scenes, helpers
// and the inbox's unread count (refreshed by notification). Every screen reads from one Hub, so a change made on one
// screen shows on the others without reloading.
import { SvelteMap } from 'svelte/reactivity';
import {
  codeOf,
  type Area,
  type Automation,
  type Device,
  type Helper,
  type Link,
  type Remote,
  type Scene,
  type User,
  type ZigbeeStatus,
} from './api/client';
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
  listLinks(): Promise<Link[]>;
  listAutomations(): Promise<Automation[]>;
  listScenes(): Promise<Scene[]>;
  listHelpers(): Promise<Helper[]>;
  /** How many notifications are unread. */
  countUnread(): Promise<number>;
  getZigbee(): Promise<ZigbeeStatus>;
  getRemote(): Promise<Remote>;
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
}

export class Hub {
  readonly home: HomeModel;
  readonly devices = new SvelteMap<string, Device>();
  readonly links = new SvelteMap<string, Link>();
  readonly automations = new SvelteMap<string, Automation>();
  readonly scenes = new SvelteMap<string, Scene>();
  readonly helpers = new SvelteMap<string, Helper>();
  /** The logged-in user. Admin-only controls are hidden from others; the hub refuses them anyway. */
  me = $state<User | null>(null);
  readonly admin = $derived(this.me?.role === 'admin');
  /** Connected through remote access. */
  away = $state(false);
  unread = $state(0);
  /** Goes up on every notification event, for the inbox to reload. */
  notified = $state(0);
  areas = $state<Area[]>([]);
  zigbee = $state<{ status: string; reason?: string | null } | null>(null);
  /** The error code of the last failed action, shown as a toast for 5 s. */
  toast = $state<string | null>(null);
  private stops: (() => void)[] = [];
  private toastTimer: unknown = null;

  constructor(private readonly deps: HubDeps) {
    this.home = new HomeModel({
      command: (id, command, params) =>
        deps.request({ type: 'command', entity: id, command, ...(params ? { params } : {}) }),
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
        { type: 'subscribe_events', topics: ['link'] },
        () => void this.reloadLinks(),
        (ev) => {
          this.linkEvent(ev);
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
      this.deps.subscribe(
        { type: 'subscribe_events', topics: ['automation_run'] },
        () => {
          void this.reloadAutomations();
          void this.reloadScenes();
          void this.reloadHelpers();
        },
        (ev) => {
          this.runEvent(ev);
        },
      ),
      this.deps.subscribe(
        { type: 'subscribe_events', topics: ['notification'] },
        () => void this.reloadUnread(),
        () => {
          this.notified++;
          void this.reloadUnread();
        },
      ),
    );
  }

  /** Follows remote access (admins only) until the returned function is called. */
  watchRemote(onChange: (r: Remote) => void): () => void {
    return this.deps.subscribe(
      { type: 'subscribe_events', topics: ['remote'] },
      () => {
        this.deps.getRemote().then(onChange, (err: unknown) => {
          this.fail(codeOf(err));
        });
      },
      (ev) => {
        if (ev.type === 'remote') onChange(ev.remote as Remote);
      },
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

  async reloadLinks(): Promise<void> {
    try {
      const list = await this.deps.listLinks();
      this.links.clear();
      for (const l of list) this.links.set(l.id, l);
    } catch {
      // the link list stays as it was
    }
  }

  linkEvent(ev: WsEvent): void {
    switch (ev.type) {
      case 'link_added':
      case 'link_updated': {
        const l = ev.link as Link;
        this.links.set(l.id, l);
        return;
      }
      case 'link_removed':
        this.links.delete(ev.link_id as string);
        return;
    }
  }

  async reloadAutomations(): Promise<void> {
    try {
      const list = await this.deps.listAutomations();
      this.automations.clear();
      for (const a of list) this.automations.set(a.id, a);
    } catch {
      // the list stays as it was
    }
  }

  /** Keeps an automation's running flag and last result current. */
  runEvent(ev: WsEvent): void {
    const a = this.automations.get(ev.automation_id as string);
    if (!a) {
      void this.reloadAutomations(); // made elsewhere
      return;
    }
    if (ev.phase === 'started') {
      this.automations.set(a.id, { ...a, running: true });
    } else if (ev.phase === 'finished') {
      // a fresh copy also has a run that turned it off (loop protection)
      void this.reloadAutomations();
    }
  }

  async reloadScenes(): Promise<void> {
    try {
      const list = await this.deps.listScenes();
      this.scenes.clear();
      for (const s of list) this.scenes.set(s.id, s);
    } catch {
      // the list stays as it was
    }
  }

  async reloadHelpers(): Promise<void> {
    try {
      const list = await this.deps.listHelpers();
      this.helpers.clear();
      for (const h of list) this.helpers.set(h.entity_id, h);
    } catch {
      // the list stays as it was
    }
  }

  async reloadUnread(): Promise<void> {
    try {
      this.unread = await this.deps.countUnread();
    } catch {
      // the count stays as it was
    }
  }

  /** Automations by name. */
  automationList(): Automation[] {
    return [...this.automations.values()].sort((a, b) =>
      a.document.name.localeCompare(b.document.name),
    );
  }

  /** Scenes by name. */
  sceneList(): Scene[] {
    return [...this.scenes.values()].sort((a, b) => a.document.name.localeCompare(b.document.name));
  }

  /** Whether an entity is in a link, as a device or as a button. */
  linked(id: string): boolean {
    for (const l of this.links.values()) {
      if (l.document.entities.includes(id)) return true;
      if ((l.document.buttons ?? []).some((b) => b.entity === id)) return true;
    }
    return false;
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
