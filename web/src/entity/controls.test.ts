import { describe, expect, it } from 'vitest';
import type { Entity } from '../home/model.svelte';
import { climateInfo, coverPosition, css, hasTarget, lightCaps, nextTarget } from './controls';
import { columns, isBinary, value } from './history';
import { optionWord } from '../home/text';

function entity(domain: string, attributes: Record<string, unknown>): Entity {
  return {
    id: `${domain}.x`,
    domain,
    device_id: '0x1',
    name: 'X',
    area_id: null,
    hidden: false,
    favorite: false,
    state: 'on',
    attributes,
    available: true,
    last_changed: '',
    last_updated: '',
  };
}

describe('controls', () => {
  it('reads light capabilities', () => {
    expect(lightCaps(entity('light', {}))).toEqual({
      brightness: false,
      colorTemp: null,
      rgb: false,
    });
    expect(lightCaps(entity('light', { brightness_pct: 10 })).brightness).toBe(true);
    const ct = lightCaps(
      entity('light', {
        supported_color_modes: ['color_temp', 'rgb'],
        min_color_temp_kelvin: 2700,
        max_color_temp_kelvin: 6000,
      }),
    );
    expect(ct).toEqual({ brightness: true, colorTemp: { min: 2700, max: 6000 }, rgb: true });
    expect(lightCaps(entity('light', { supported_color_modes: ['color_temp'] })).colorTemp).toEqual(
      {
        min: 2200,
        max: 6500,
      },
    );
  });

  it('steps a thermostat within its range', () => {
    const c = climateInfo(
      entity('climate', {
        current_temperature: 19,
        target_temperature: 20,
        min_temp: 5,
        max_temp: 21,
        temp_step: 0.5,
        hvac_modes: ['off', 'heat', 3],
        hvac_action: 'heating',
      }),
    );
    expect(c.modes).toEqual(['off', 'heat']);
    expect(c.action).toBe('heating');
    expect(nextTarget(c, 1)).toBe(20.5);
    expect(nextTarget(c, -1)).toBe(19.5);
    expect(nextTarget(c, 10)).toBe(21);
    expect(nextTarget({ ...c, target: null, current: null }, 0)).toBe(13);
    const d = climateInfo(entity('climate', {}));
    expect(d).toMatchObject({ min: 5, max: 35, step: 0.5, modes: [], action: null, target: null });
    expect(d.options).toEqual([]);
  });

  it('knows when a mode has no target', () => {
    const none = climateInfo(entity('climate', { target_temperature: null }));
    for (const m of ['auto', 'dry', 'fan_only', 'off']) expect(hasTarget(none, m)).toBe(false);
    expect(hasTarget(none, 'heat')).toBe(true);
    expect(hasTarget(climateInfo(entity('climate', { target_temperature: 22 })), 'dry')).toBe(true);
  });

  it("lists an AC's fan and swing options", () => {
    const c = climateInfo(
      entity('climate', {
        fan_modes: ['low', 'high', 7],
        fan_mode: 'high',
        swing_modes: ['stopped', 'range_full'],
      }),
    );
    expect(c.options).toEqual([
      { attr: 'fan_mode', command: 'set_fan_mode', choices: ['low', 'high'], current: 'high' },
      {
        attr: 'swing_mode',
        command: 'set_swing_mode',
        choices: ['stopped', 'range_full'],
        current: null,
      },
    ]);
    expect(optionWord('range_full')).toBe('Full range');
    expect(optionWord('fixed_center_left')).toBe('Fixed center left');
  });

  it('reads a cover position only when supported', () => {
    expect(coverPosition(entity('cover', { position: 40 }))).toBeNull();
    expect(coverPosition(entity('cover', { position: 40, supports_position: true }))).toBe(40);
  });

  it('writes css colours', () => {
    expect(css([1, 2, 3])).toBe('rgb(1, 2, 3)');
  });
});

describe('history columns', () => {
  it('maps states to values', () => {
    expect(value(3.5)).toBe(3.5);
    expect(value('on')).toBe(1);
    expect(value('off')).toBe(0);
    expect(value('unavailable')).toBeNull();
    expect(
      isBinary([
        { t: '', state: 'on' },
        { t: '', state: null },
      ]),
    ).toBe(true);
    expect(isBinary([{ t: '', state: 2 }])).toBe(false);
    expect(isBinary([])).toBe(false);
  });

  it('clips to from and runs on to now', () => {
    const from = new Date('2026-12-10T00:00:00Z');
    const now = new Date('2026-12-10T06:00:00Z');
    const [xs, ys] = columns(
      [
        { t: '2026-12-09T23:00:00Z', state: 20 },
        { t: '2026-12-10T03:00:00Z', state: 21 },
        { t: 'bad', state: 1 },
      ],
      from,
      now,
    );
    expect(xs).toEqual([
      from.getTime() / 1000,
      Date.parse('2026-12-10T03:00:00Z') / 1000,
      now.getTime() / 1000,
    ]);
    expect(ys).toEqual([20, 21, 21]);
    expect(columns([], from, now)).toEqual([[], []]);
  });
});
