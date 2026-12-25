// What an entity page can control, from the entity's attributes
// (entity-model.md §4). The page shows only the controls a device supports.
import type { Key } from '../i18n';
import { ADJUST_MS, type Entity, type HomeModel } from '../home/model.svelte';

export interface LightCaps {
  brightness: boolean;
  colorTemp: { min: number; max: number } | null;
  rgb: boolean;
}

export function lightCaps(e: Entity): LightCaps {
  const a = e.attributes;
  const modes = Array.isArray(a.supported_color_modes)
    ? (a.supported_color_modes as unknown[])
    : [];
  const ct = modes.includes('color_temp');
  const rgb = modes.includes('rgb');
  const min = typeof a.min_color_temp_kelvin === 'number' ? a.min_color_temp_kelvin : 2200;
  const max = typeof a.max_color_temp_kelvin === 'number' ? a.max_color_temp_kelvin : 6500;
  return {
    brightness: ct || rgb || modes.includes('brightness') || typeof a.brightness_pct === 'number',
    colorTemp: ct ? { min, max } : null,
    rgb,
  };
}

/** The colour swatches of a colour light, with their names. */
export const SWATCHES: { key: Key; rgb: [number, number, number] }[] = [
  { key: 'colors.red', rgb: [255, 0, 0] },
  { key: 'colors.orange', rgb: [255, 128, 0] },
  { key: 'colors.yellow', rgb: [255, 220, 0] },
  { key: 'colors.green', rgb: [0, 200, 0] },
  { key: 'colors.cyan', rgb: [0, 200, 255] },
  { key: 'colors.blue', rgb: [0, 64, 255] },
  { key: 'colors.purple', rgb: [160, 0, 255] },
  { key: 'colors.pink', rgb: [255, 64, 160] },
];

export function css(rgb: readonly number[]): string {
  return `rgb(${rgb.map(String).join(', ')})`;
}

export interface ClimateInfo {
  current: number | null;
  target: number | null;
  min: number;
  max: number;
  step: number;
  modes: string[];
  action: string | null;
  /** Fan and swing options (entity-model §4.7), each empty if the device has none. */
  options: ClimateOption[];
}

/** One optional climate setting: its command, choices and current choice. */
export interface ClimateOption {
  attr: 'fan_mode' | 'swing_mode' | 'swing_horizontal_mode';
  command: 'set_fan_mode' | 'set_swing_mode' | 'set_swing_horizontal_mode';
  choices: string[];
  current: string | null;
}

const strings = (v: unknown): string[] =>
  Array.isArray(v) ? (v as unknown[]).filter((m): m is string => typeof m === 'string') : [];

export function climateInfo(e: Entity): ClimateInfo {
  const a = e.attributes;
  const num = (v: unknown, d: number | null) => (typeof v === 'number' ? v : d);
  const options: ClimateOption[] = (
    [
      ['fan_mode', 'set_fan_mode'],
      ['swing_mode', 'set_swing_mode'],
      ['swing_horizontal_mode', 'set_swing_horizontal_mode'],
    ] as const
  )
    .map(([attr, command]) => ({
      attr,
      command,
      choices: strings(a[`${attr}s`]),
      current: typeof a[attr] === 'string' ? a[attr] : null,
    }))
    .filter((o) => o.choices.length > 0);
  return {
    current: num(a.current_temperature, null),
    target: num(a.target_temperature, null),
    min: num(a.min_temp, 5) ?? 5,
    max: num(a.max_temp, 35) ?? 35,
    step: num(a.temp_step, 0.5) ?? 0.5,
    modes: strings(a.hvac_modes),
    action: typeof a.hvac_action === 'string' ? a.hvac_action : null,
    options,
  };
}

/** The target after `steps` presses of + (or − if negative), clamped and on the step grid. */
export function nextTarget(c: ClimateInfo, steps: number): number {
  const from = c.target ?? c.current ?? (c.min + c.max) / 2;
  const v = Math.round((from + steps * c.step) / c.step) * c.step;
  return Math.min(c.max, Math.max(c.min, Math.round(v * 10) / 10));
}

/**
 * Whether a target temperature can be set. An AC has none in some modes; a
 * thermostat that heats or cools has one even before it reports it.
 */
export function hasTarget(c: ClimateInfo, state: unknown): boolean {
  return c.target !== null || state === 'heat' || state === 'cool';
}

/** Sets the target temperature; changes in quick succession are sent as one. */
export function setTarget(home: HomeModel, id: string, temperature: number): void {
  home.set(id, {
    command: 'set_temperature',
    param: 'temperature',
    field: 'target_temperature',
    value: temperature,
    delay: ADJUST_MS,
  });
}

/** The cover's position, or null if it doesn't report one. */
export function coverPosition(e: Entity): number | null {
  const a = e.attributes;
  return a.supports_position === true && typeof a.position === 'number' ? a.position : null;
}
