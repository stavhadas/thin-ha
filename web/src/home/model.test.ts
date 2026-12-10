import { describe, expect, it } from 'vitest';
import { CONFIRM_MS, HomeModel, type Entity } from './model.svelte';
import { eventWord, icon, stateText, when, word, zigbeeBanner } from './text';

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
