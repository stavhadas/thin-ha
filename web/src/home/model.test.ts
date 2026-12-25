import { describe, expect, it } from 'vitest';
import { ADJUST_MS, CONFIRM_MS, HomeModel, type Change, type Entity } from './model.svelte';
import { eventWord, icon, isOn, stateText, when, word, zigbeeBanner } from './text';

function entity(over: Partial<Entity>): Entity {
  return {
    id: 'switch.a',
    domain: 'switch',
    device_id: '0x1',
    name: 'A',
    area_id: null,
    hidden: false,
    favorite: false,
    state: 'off',
    attributes: {},
    available: true,
    last_changed: '',
    last_updated: '',
    ...over,
  };
}

function setup(reject?: string) {
  const errors: string[] = [];
  const commands: [string, string][] = [];
  const timers = new Map<number, () => void>();
  let next = 1;
  const model = new HomeModel({
    command: (id, cmd) => {
      commands.push([id, cmd]);
      return reject
        ? Promise.reject(Object.assign(new Error(), { code: reject }))
        : Promise.resolve({});
    },
    onError: (c) => errors.push(c),
    setTimeout: (fn) => {
      timers.set(next, fn);
      return next++;
    },
    clearTimeout: (h) => timers.delete(h as number),
  });
  const fire = () => {
    for (const fn of [...timers.values()]) fn();
    timers.clear();
  };
  return { model, errors, commands, timers, fire };
}

const flush = () => new Promise((r) => setTimeout(r, 0));

describe('HomeModel', () => {
  it('groups favorites, areas in order and unassigned', () => {
    const { model } = setup();
    expect(model.loaded).toBe(false);
    model.snapshot({
      entities: [
        entity({ id: 'switch.f', name: 'Fav', favorite: true, area_id: 'area_1' }),
        entity({ id: 'switch.k', name: 'Kitchen', area_id: 'area_2' }),
        entity({ id: 'switch.l', name: 'Lounge', area_id: 'area_1' }),
        entity({ id: 'switch.u', name: 'Loose' }),
        entity({ id: 'switch.g', name: 'Ghost area', area_id: 'area_9' }),
        entity({ id: 'switch.h', name: 'Hidden', hidden: true }),
      ],
    });
    const s = model.sections([
      { id: 'area_2', name: 'Kitchen', order: 2 },
      { id: 'area_1', name: 'Living', order: 1 },
      { id: 'area_3', name: 'Empty', order: 3 },
    ]);
    expect(s.map((x) => [x.key, x.tiles.map((t) => t.entity.id)])).toEqual([
      ['favorites', ['switch.f']],
      ['area_1', ['switch.l']],
      ['area_2', ['switch.k']],
      ['unassigned', ['switch.g', 'switch.u']],
    ]);
    expect(model.empty).toBe(false);
    model.snapshot({});
    expect(model.empty).toBe(true);
  });

  it('toggles optimistically and settles on the reported state', () => {
    const { model, commands, timers } = setup();
    model.snapshot({ entities: [entity({})] });
    model.toggle('switch.a');
    model.toggle('switch.a'); // ignored while pending
    expect(commands).toEqual([['switch.a', 'turn_on']]);
    let tile = model.sections([])[0]?.tiles[0];
    expect(tile).toMatchObject({ state: 'on', pending: true });
    model.event({
      type: 'state_changed',
      entity_id: 'switch.a',
      state: 'on',
      available: true,
      attributes: {},
    });
    tile = model.sections([])[0]?.tiles[0];
    expect(tile).toMatchObject({ state: 'on', pending: false });
    expect(timers.size).toBe(0);
    model.toggle('switch.a');
    expect(commands.at(-1)).toEqual(['switch.a', 'turn_off']);
  });

  it('rolls back when the state is not confirmed in time', () => {
    const { model, errors, fire } = setup();
    model.snapshot({ entities: [entity({})] });
    model.toggle('switch.a');
    expect(CONFIRM_MS).toBe(5000);
    fire();
    expect(errors).toEqual(['not_confirmed']);
    expect(model.sections([])[0]?.tiles[0]).toMatchObject({ state: 'off', pending: false });
  });

  it('rolls back when the command fails', async () => {
    const { model, errors } = setup('entity_unavailable');
    model.snapshot({ entities: [entity({})] });
    model.toggle('switch.a');
    await flush();
    expect(errors).toEqual(['entity_unavailable']);
    expect(model.sections([])[0]?.tiles[0]?.pending).toBe(false);
  });

  it('does not toggle sensors, unavailable or unknown entities', () => {
    const { model, commands } = setup();
    model.snapshot({
      entities: [
        entity({ id: 'binary_sensor.d', domain: 'binary_sensor' }),
        entity({ id: 'switch.x', available: false }),
      ],
    });
    model.toggle('binary_sensor.d');
    model.toggle('switch.x');
    model.toggle('switch.none');
    expect(commands).toEqual([]);
  });

  it('applies added, updated and removed entities; a snapshot settles pending toggles', () => {
    const { model, timers } = setup();
    model.snapshot({ entities: [entity({})] });
    model.toggle('switch.a');
    model.snapshot({ entities: [entity({ state: 'on' })] });
    expect(timers.size).toBe(0);
    model.event({
      type: 'entity_added',
      entity: entity({ id: 'light.b', domain: 'light', name: 'B' }),
    });
    model.event({
      type: 'entity_updated',
      entity: entity({ id: 'light.b', domain: 'light', name: 'Bee' }),
    });
    model.event({ type: 'state_changed', entity_id: 'light.unknown', state: 'on' });
    model.event({ type: 'device_added' });
    model.toggle('light.b');
    model.event({ type: 'entity_removed', entity_id: 'light.b' });
    expect(timers.size).toBe(0);
    expect(model.sections([])[0]?.tiles.map((t) => t.entity.name)).toEqual(['A']);
  });
});

describe('settings', () => {
  const id = 'climate.ac';
  const ac = (state = 'cool', target: number | null = 22) =>
    entity({ id, domain: 'climate', state, attributes: { target_temperature: target } });
  const temp = (value: number): Change => ({
    command: 'set_temperature',
    param: 'temperature',
    field: 'target_temperature',
    value,
    delay: ADJUST_MS,
  });
  const mode = (value: string): Change => ({
    command: 'set_mode',
    param: 'mode',
    field: 'state',
    value,
  });

  function start(e = ac()) {
    const sent: [string, unknown][] = [];
    const errors: string[] = [];
    const replies: { ok: () => void; fail: (code: string) => void }[] = [];
    const timers = new Map<number, { fn: () => void; ms: number }>();
    let next = 1;
    const model = new HomeModel({
      command: (_id, cmd, params) => {
        sent.push([cmd, Object.values(params ?? {})[0]]);
        return new Promise((resolve, reject) => {
          replies.push({
            ok: () => {
              resolve({});
            },
            fail: (code) => {
              reject(Object.assign(new Error(), { code }));
            },
          });
        });
      },
      onError: (c) => errors.push(c),
      setTimeout: (fn, ms) => {
        timers.set(next, { fn, ms });
        return next++;
      },
      clearTimeout: (h) => timers.delete(h as number),
    });
    model.snapshot({ entities: [e] });
    const fire = (ms: number) => {
      for (const [h, x] of [...timers]) {
        if (x.ms !== ms) continue;
        timers.delete(h);
        x.fn();
      }
    };
    const report = (r: Entity) => {
      model.event({ type: 'state_changed', entity_id: id, ...r });
    };
    const target = () => model.tile(id)?.entity.attributes.target_temperature;
    return { model, sent, errors, replies, timers, fire, report, target };
  }

  it('adds up quick presses, sends one command and settles on the report', async () => {
    const s = start();
    for (const v of [23, 24, 25, 26, 27]) s.model.set(id, temp(v));
    expect(s.target()).toBe(27);
    expect(s.model.get(id)?.attributes.target_temperature).toBe(22);
    expect(s.sent).toEqual([]);
    s.fire(ADJUST_MS);
    expect(s.sent).toEqual([['set_temperature', 27]]);
    s.replies[0]?.ok();
    await flush();
    s.report(ac('cool', 22)); // an old report
    expect(s.target()).toBe(27);
    expect(s.model.tile(id)?.pending).toBe(true);
    s.report(ac('cool', 27));
    expect(s.model.tile(id)?.pending).toBe(false);
    expect(s.timers.size).toBe(0);
    expect(s.errors).toEqual([]);
  });

  it('sends nothing when the value is back where it was, unless one is on its way', () => {
    const s = start();
    s.model.set(id, temp(23));
    s.model.set(id, temp(22));
    s.fire(ADJUST_MS);
    expect(s.sent).toEqual([]);
    expect(s.model.tile(id)?.pending).toBe(false);
    s.model.set(id, temp(23));
    s.fire(ADJUST_MS);
    s.model.set(id, temp(22));
    s.fire(ADJUST_MS);
    expect(s.sent.map((x) => x[1])).toEqual([23, 22]);
  });

  it('rolls back when nothing is reported, and accepts a rounded value', async () => {
    const s = start();
    s.model.set(id, temp(25));
    s.fire(ADJUST_MS);
    s.fire(CONFIRM_MS); // not accepted yet: no timeout is running
    expect(s.target()).toBe(25);
    s.replies[0]?.ok();
    await flush();
    s.fire(CONFIRM_MS);
    expect(s.target()).toBe(22);
    expect(s.errors).toEqual(['not_confirmed']);

    s.model.set(id, temp(25.5));
    s.fire(ADJUST_MS);
    s.replies[1]?.ok();
    await flush();
    s.report(ac('cool', 25));
    s.fire(CONFIRM_MS);
    expect(s.target()).toBe(25);
    expect(s.errors).toHaveLength(1);
  });

  it('rolls back a failed command, but not one that was replaced', async () => {
    const s = start();
    s.model.set(id, temp(25));
    s.fire(ADJUST_MS);
    s.model.set(id, temp(26));
    s.replies[0]?.fail('adapter_unavailable');
    await flush();
    expect(s.target()).toBe(26);
    expect(s.errors).toEqual([]);
    s.fire(ADJUST_MS);
    s.replies[1]?.fail('adapter_unavailable');
    await flush();
    expect(s.target()).toBe(22);
    expect(s.errors).toEqual(['adapter_unavailable']);
  });

  it('sends a waiting temperature before a mode', () => {
    const s = start();
    s.model.set(id, temp(25));
    s.model.set(id, mode('fan_only'));
    expect(s.sent).toEqual([
      ['set_temperature', 25],
      ['set_mode', 'fan_only'],
    ]);
    expect(s.model.tile(id)?.state).toBe('fan_only');
    s.model.snapshot({ entities: [ac('fan_only', 25)] });
    expect(s.model.tile(id)?.pending).toBe(false);
  });

  it('drops settings of an unavailable or removed entity', () => {
    const s = start();
    s.model.set(id, temp(25));
    s.report({ ...ac(), available: false });
    expect(s.timers.size).toBe(0);
    s.model.set(id, temp(25)); // ignored
    expect(s.model.tile(id)?.pending).toBe(false);
    s.report(ac());
    s.model.set(id, temp(25));
    s.model.event({ type: 'entity_removed', entity_id: id });
    expect(s.timers.size).toBe(0);
  });
});

describe('tile text', () => {
  const tile = (
    e: Partial<Entity>,
    state: Entity['state'] = 'state' in e ? (e.state ?? null) : 'off',
    pending = false,
  ) => ({
    entity: entity(e),
    state,
    pending,
    toggles: true,
  });

  it('says what the state means', () => {
    expect(stateText(tile({ available: false }))).toBe('⚠ Unavailable');
    expect(stateText(tile({ state: null }))).toBe('Unknown');
    expect(stateText(tile({ domain: 'sensor', state: 21.4, attributes: { unit: '°C' } }))).toBe(
      '21.4 °C',
    );
    expect(stateText(tile({ domain: 'sensor', state: 3, attributes: {} }))).toBe('3');
    expect(stateText(tile({ domain: 'sensor', state: null }))).toBe('Unknown');
    expect(stateText(tile({ state: 'on' }))).toBe('On');
    expect(
      stateText(tile({ domain: 'light', state: 'on', attributes: { brightness_pct: 40 } })),
    ).toBe('On · 40%');
    expect(
      stateText(
        tile({ domain: 'light', state: 'on', attributes: { brightness_pct: 40 } }, 'on', true),
      ),
    ).toBe('On');
    expect(stateText(tile({ domain: 'binary_sensor', device_class: 'contact', state: 'on' }))).toBe(
      'Open',
    );
    expect(
      stateText(tile({ domain: 'binary_sensor', device_class: 'occupancy', state: 'off' })),
    ).toBe('Clear');
    expect(stateText(tile({ domain: 'binary_sensor', device_class: null, state: 'off' }))).toBe(
      'Off',
    );
  });

  it('highlights what is on', () => {
    for (const state of ['heat', 'cool', 'auto', 'dry', 'fan_only']) {
      expect(isOn(tile({ domain: 'climate', state }))).toBe(true);
    }
    expect(isOn(tile({ domain: 'climate', state: 'off' }))).toBe(false);
    expect(isOn(tile({ domain: 'climate', state: 'unknown' }))).toBe(false);
    expect(isOn(tile({ domain: 'climate', state: 'cool', available: false }))).toBe(false);
    expect(isOn(tile({ state: 'on' }))).toBe(true);
    expect(isOn(tile({ state: 'off' }))).toBe(false);
    expect(isOn(tile({ domain: 'cover', state: 'open' }))).toBe(true);
    expect(isOn(tile({ domain: 'lock', state: 'unlocked' }))).toBe(true);
    expect(isOn(tile({ domain: 'lock', state: 'locked' }))).toBe(false);
    expect(isOn(tile({ domain: 'sensor', state: 21 }))).toBe(false);
  });

  it('picks an icon', () => {
    expect(icon(entity({ domain: 'light' }))).toBe('💡');
    expect(icon(entity({ domain: 'binary_sensor', device_class: 'contact' }))).toBe('🚪');
    expect(icon(entity({ domain: 'sensor' }))).toBe('📈');
    expect(icon(entity({ domain: 'sensor', device_class: 'battery' }))).toBe('🔋');
    expect(icon(entity({ domain: 'helper' }))).toBe('•');
  });

  it('summarises every domain', () => {
    expect(stateText(tile({ domain: 'cover', state: 'open', attributes: { position: 40 } }))).toBe(
      'Open · 40%',
    );
    expect(stateText(tile({ domain: 'cover', state: 'open', attributes: { position: 100 } }))).toBe(
      'Open',
    );
    expect(stateText(tile({ domain: 'cover', state: 'closing' }))).toBe('Closing…');
    expect(
      stateText(
        tile({ domain: 'climate', state: 'heat', attributes: { target_temperature: 20.5 } }),
      ),
    ).toBe('Heat · 20.5 °C');
    expect(
      stateText(
        tile({ domain: 'climate', state: 'off', attributes: { target_temperature: 20.5 } }),
      ),
    ).toBe('Off');
    expect(stateText(tile({ domain: 'lock', state: 'locked' }))).toBe('Locked');
    expect(stateText(tile({ domain: 'lock', state: 'jammed' }))).toBe('⚠ Jammed');
    expect(stateText(tile({ domain: 'event', state: 'unknown' }))).toBe('No presses yet');
    expect(
      stateText(
        tile({
          domain: 'event',
          state: '2026-12-10T10:00:00.000Z',
          attributes: { event_type: '1_double' },
        }),
      ),
    ).toBe('Double press');
    expect(stateText(tile({ domain: 'sensor', state: 21.456, attributes: { unit: '°C' } }))).toBe(
      '21.5 °C',
    );
    expect(stateText(tile({ domain: 'sensor', state: 'high' }))).toBe('Unknown');
  });

  it('formats times and words', () => {
    expect(when('not a time')).toBe('');
    expect(when('2026-12-10T10:00:00.000Z')).not.toBe('');
    expect(word('heating')).toBe('Heating');
    expect(word(42)).toBe('Unknown');
    expect(eventWord('hold')).toBe('Long press');
    expect(eventWord('brightness_up')).toBe('Pressed');
    expect(eventWord(undefined)).toBe('Pressed');
  });

  it('exposes entities and tiles', () => {
    const { model } = setup();
    model.snapshot({ entities: [entity({ id: 'switch.h', hidden: true })] });
    expect(model.get('switch.h')?.hidden).toBe(true);
    expect(model.list()).toHaveLength(1);
    expect(model.tile('switch.h')?.toggles).toBe(true);
    expect(model.tile('switch.none')).toBeUndefined();
  });

  it('explains why Zigbee is not ready', () => {
    expect(zigbeeBanner('ready')).toBeNull();
    expect(zigbeeBanner('starting')).toBe('Zigbee is starting…');
    expect(zigbeeBanner('down', 'coordinator_not_found')).toMatch(/not plugged in/);
    expect(zigbeeBanner('degraded', 'coordinator_firmware_too_old')).toMatch(/firmware/);
    expect(zigbeeBanner('down', 'z2m_exited')).toBe('Zigbee is not running. Retrying…');
  });
});
