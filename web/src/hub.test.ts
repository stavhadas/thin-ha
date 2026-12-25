import { describe, expect, it } from 'vitest';
import { ApiError, type Area, type Automation, type Device } from './api/client';
import type { WsEvent } from './api/ws';
import { Hub, TOAST_MS } from './hub.svelte';

const flush = () => new Promise((r) => setTimeout(r, 0));

const device = (id: string, name: string, area_id: string | null = null): Device => ({
  id,
  adapter: 'zigbee',
  name,
  area_id,
  power_source: 'mains',
  status: 'ready',
  available: true,
});

function setup(
  opts: {
    reject?: Error;
    areas?: Area[] | Error;
    automations?: Automation[];
    unread?: number;
  } = {},
) {
  const subs: {
    message: Record<string, unknown>;
    onResult: (d: unknown) => void;
    onEvent: (e: WsEvent) => void;
  }[] = [];
  const sent: Record<string, unknown>[] = [];
  const timers = new Map<number, () => void>();
  let next = 1;
  let stopped = 0;
  const hub = new Hub({
    request: (m) => {
      sent.push(m);
      return opts.reject ? Promise.reject(opts.reject) : Promise.resolve({});
    },
    subscribe: (message, onResult, onEvent) => {
      subs.push({ message, onResult, onEvent });
      return () => {
        stopped++;
      };
    },
    listAreas: () =>
      opts.areas instanceof Error
        ? Promise.reject(opts.areas)
        : Promise.resolve(
            opts.areas ?? [
              { id: 'b', name: 'Bedroom', order: 1 },
              { id: 'a', name: 'Attic', order: 0 },
            ],
          ),
    listDevices: () => Promise.resolve([device('0x2', 'Zed', 'a'), device('0x1', 'Amp')]),
    listLinks: () => Promise.resolve([]),
    listAutomations: () => Promise.resolve(opts.automations ?? []),
    listScenes: () => Promise.resolve([]),
    listHelpers: () => Promise.resolve([]),
    countUnread: () => Promise.resolve(opts.unread ?? 0),
    getRemote: () =>
      Promise.resolve({ available: true, mode: 'off', status: 'off', signed_in: false }),
    getZigbee: () =>
      Promise.resolve({ adapter_status: 'ready', permit_join: { open: false } } as never),
    setTimeout: (fn) => {
      timers.set(next, fn);
      return next++;
    },
    clearTimeout: (h) => timers.delete(h as number),
  });
  return { hub, subs, sent, timers, stopped: () => stopped };
}

describe('Hub', () => {
  it('loads areas, devices, entities and Zigbee status', async () => {
    const { hub, subs } = setup();
    hub.start();
    await flush();
    expect(hub.areas.map((a) => a.id)).toEqual(['a', 'b']);
    expect(hub.areaName('b')).toBe('Bedroom');
    expect(hub.areaName(null)).toBeUndefined();
    expect(subs.map((s) => s.message)).toEqual([
      { type: 'subscribe_states' },
      { type: 'subscribe_events', topics: ['device'] },
      { type: 'subscribe_events', topics: ['link'] },
      { type: 'subscribe_events', topics: ['zigbee'] },
      { type: 'subscribe_events', topics: ['automation_run'] },
      { type: 'subscribe_events', topics: ['notification'] },
    ]);
    const [states, devices, , zigbee] = subs;
    states?.onResult({
      entities: [
        { id: 'switch.b', device_id: '0x1', name: 'B', domain: 'switch', attributes: {} },
        { id: 'switch.a', device_id: '0x1', name: 'A', domain: 'switch', attributes: {} },
        { id: 'switch.c', device_id: '0x2', name: 'C', domain: 'switch', attributes: {} },
      ],
    });
    expect(hub.entitiesOf('0x1').map((e) => e.id)).toEqual(['switch.a', 'switch.b']);
    expect(hub.entity('switch.c')?.name).toBe('C');

    devices?.onResult({});
    await flush();
    expect(hub.deviceList().map((d) => d.name)).toEqual(['Amp', 'Zed']);
    devices?.onEvent({ type: 'device_updated', device: device('0x1', 'Bob') });
    expect(hub.devices.get('0x1')?.name).toBe('Bob');
    devices?.onEvent({ type: 'device_removed', device_id: '0x2' });
    devices?.onEvent({ type: 'other' });
    expect(hub.deviceList().map((d) => d.id)).toEqual(['0x1']);

    zigbee?.onResult({});
    await flush();
    expect(hub.zigbee).toEqual({ status: 'ready', reason: undefined });
    zigbee?.onEvent({ type: 'adapter_status', status: 'down', reason: 'coordinator_not_found' });
    expect(hub.zigbee).toEqual({ status: 'down', reason: 'coordinator_not_found' });
  });

  it('keeps going without areas', async () => {
    const { hub } = setup({ areas: new Error('x') });
    await hub.reloadAreas();
    expect(hub.areas).toEqual([]);
  });

  it('sends commands with params and toasts failures', async () => {
    const ok = setup();
    expect(await ok.hub.command('light.x', 'turn_on', { brightness_pct: 5 })).toBe(true);
    expect(ok.sent).toEqual([
      { type: 'command', entity: 'light.x', command: 'turn_on', params: { brightness_pct: 5 } },
    ]);

    const bad = setup({ reject: Object.assign(new Error(), { code: 'entity_unavailable' }) });
    expect(await bad.hub.command('light.x', 'turn_off')).toBe(false);
    expect(bad.hub.toast).toBe('entity_unavailable');
    for (const fn of bad.timers.values()) fn();
    expect(bad.hub.toast).toBeNull();
    expect(TOAST_MS).toBe(5000);
  });

  it('runs API calls and toasts their errors', async () => {
    const { hub } = setup();
    expect(await hub.run(() => Promise.resolve(3))).toBe(3);
    expect(await hub.run<number>(() => Promise.reject(new ApiError(412)))).toBeUndefined();
    expect(hub.toast).toBe('conflict');
    await hub.run(() => Promise.reject(new ApiError(409, 'device_not_responding')));
    expect(hub.toast).toBe('device_not_responding');
  });

  it('follows links', async () => {
    const { hub, subs } = setup();
    hub.start();
    const links = subs[2];
    const l = {
      id: 'lnk_1',
      document: {
        version: 1,
        name: 'Hall',
        entities: ['switch.a'],
        buttons: [{ entity: 'event.b', event_type: '1_single' }],
      },
      paused: false,
      created_at: '',
      updated_at: '',
    };
    links?.onEvent({ type: 'link_added', link: l });
    expect(hub.linked('switch.a')).toBe(true);
    expect(hub.linked('event.b')).toBe(true);
    expect(hub.linked('switch.z')).toBe(false);
    links?.onEvent({ type: 'link_updated', link: { ...l, paused: true } });
    expect(hub.links.get('lnk_1')?.paused).toBe(true);
    links?.onEvent({ type: 'link_removed', link_id: 'lnk_1' });
    expect(hub.linked('switch.a')).toBe(false);
    links?.onResult({});
    await flush();
    expect(hub.links.size).toBe(0);
  });

  it('follows automation runs and the unread count', async () => {
    const a: Automation = {
      id: 'aut_1',
      document: {
        version: 1,
        name: 'Hall',
        enabled: true,
        mode: 'single',
        triggers: [],
        actions: [],
      },
      problems: [],
      created_at: '',
      updated_at: '',
    };
    const { hub, subs } = setup({ automations: [a], unread: 3 });
    hub.start();
    const runs = subs[4];
    const inbox = subs[5];
    expect(runs?.message.topics).toEqual(['automation_run']);
    runs?.onResult({});
    inbox?.onResult({});
    await flush();
    expect(hub.automationList().map((x) => x.id)).toEqual(['aut_1']);
    expect(hub.unread).toBe(3);
    runs?.onEvent({ type: 'automation_run', automation_id: 'aut_1', phase: 'started' });
    expect(hub.automations.get('aut_1')?.running).toBe(true);
    runs?.onEvent({ type: 'automation_run', automation_id: 'aut_1', phase: 'finished' });
    await flush();
    expect(hub.automations.get('aut_1')?.running).toBeUndefined();
    inbox?.onEvent({ type: 'notification' });
    expect(hub.notified).toBe(1);
  });

  it('unsubscribes on stop', () => {
    const { hub, stopped } = setup();
    hub.start();
    hub.stop();
    expect(stopped()).toBe(6);
  });
});
