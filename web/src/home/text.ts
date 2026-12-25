// What a tile says (ux.md §6: plain words, never raw states).
import { t, type Key } from '../i18n';
import type { Entity, Tile } from './model.svelte';

/** binary_sensor on/off words by device class (entity-model §4.3). */
const BINARY: Record<string, [Key, Key]> = {
  contact: ['state.open', 'state.closed'],
  occupancy: ['state.detected', 'state.clear'],
  motion: ['state.detected', 'state.clear'],
  water_leak: ['state.leak', 'state.dry'],
  smoke: ['state.smoke', 'state.clear'],
  vibration: ['state.vibrating', 'state.still'],
  tamper: ['state.tampered', 'state.ok'],
  battery_low: ['state.low', 'state.ok'],
};

const WORDS: Record<string, Key> = {
  open: 'state.open',
  closed: 'state.closed',
  opening: 'state.opening',
  closing: 'state.closing',
  locked: 'state.locked',
  unlocked: 'state.unlocked',
  jammed: 'state.jammed',
  off: 'state.off',
  heat: 'state.heat',
  cool: 'state.cool',
  auto: 'state.auto',
  idle: 'state.idle',
  heating: 'state.heating',
  cooling: 'state.cooling',
  dry: 'state.dry',
  fan_only: 'state.fan_only',
};

const OPTIONS: Record<string, Key> = {
  auto: 'option.auto',
  quiet: 'option.quiet',
  low: 'option.low',
  medium_low: 'option.medium_low',
  medium: 'option.medium',
  medium_high: 'option.medium_high',
  high: 'option.high',
  strong: 'option.strong',
  stopped: 'option.stopped',
  range_full: 'option.range_full',
};

/**
 * The word for a fan or swing option (entity-model §4.7). Devices name
 * their own positions, e.g. fixed_center_left; those read "Fixed center left".
 */
export function optionWord(option: string): string {
  const key = OPTIONS[option];
  if (key) return t(key);
  const s = option.replace(/_/g, ' ');
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/** The word for a state or mode (cover, climate, lock, hvac_action). */
export function word(state: unknown): string {
  const key = typeof state === 'string' ? WORDS[state] : undefined;
  return key ? t(key) : t('state.unknown');
}

/**
 * The word for a state value an automation names, e.g. "Detected" for a
 * motion sensor's on. Values without a word are shown as they are.
 */
export function valueWord(e: Entity | undefined, value: string): string {
  if (e?.domain === 'binary_sensor' && (value === 'on' || value === 'off')) {
    const pair = BINARY[String(e.attributes.device_class)];
    if (pair) return t(pair[value === 'on' ? 0 : 1]);
  }
  if (value === 'on') return t('state.on');
  if (value === 'active') return t('state.active');
  if (value === 'paused') return t('state.paused');
  if (value === 'unavailable') return t('state.unavailable');
  const key = WORDS[value];
  return key ? t(key) : value;
}

/** A number with its unit, e.g. "21.4 °C". */
export function measurement(value: number, unit: unknown): string {
  const v = Math.round(value * 10) / 10;
  return t('state.measurement', { value: v, unit: typeof unit === 'string' ? unit : '' }).trim();
}

const EVENT_WORDS: [RegExp, Key][] = [
  [/single$/, 'state.press_single'],
  [/double$/, 'state.press_double'],
  [/(hold|long)$/, 'state.press_hold'],
  [/release$/, 'state.press_release'],
];

/** The word for a button's last event type. */
export function eventWord(type: unknown): string {
  if (typeof type !== 'string') return t('state.pressed');
  for (const [re, key] of EVENT_WORDS) if (re.test(type)) return t(key);
  return t('state.pressed');
}

export function stateText(tile: Tile): string {
  const e = tile.entity;
  const a = e.attributes;
  if (!e.available) return t('state.unavailable');
  switch (e.domain) {
    case 'sensor':
      return typeof tile.state === 'number' ? measurement(tile.state, a.unit) : t('state.unknown');
    case 'event':
      return tile.state === 'unknown' || tile.state === null
        ? t('state.no_events')
        : eventWord(a.event_type);
    case 'cover':
      if (tile.state === 'open' && typeof a.position === 'number' && a.position < 100) {
        return t('state.with_pct', { state: word('open'), pct: a.position });
      }
      return word(tile.state);
    case 'climate':
      if (tile.state !== 'off' && typeof a.target_temperature === 'number') {
        return t('state.with_value', {
          state: word(tile.state),
          value: measurement(a.target_temperature, '°C'),
        });
      }
      return word(tile.state);
    case 'lock':
      return word(tile.state);
  }
  if (tile.state !== 'on' && tile.state !== 'off') return t('state.unknown');
  const on = tile.state === 'on';
  if (e.domain === 'binary_sensor') {
    const words = BINARY[e.device_class ?? ''] ?? ['state.on', 'state.off'];
    return t(on ? words[0] : words[1]);
  }
  const pct = a.brightness_pct;
  if (on && e.domain === 'light' && typeof pct === 'number' && !tile.pending) {
    return t('state.on_brightness', { pct });
  }
  return t(on ? 'state.on' : 'state.off');
}

const CLIMATE_ON = new Set(['heat', 'cool', 'auto', 'dry', 'fan_only']);

/** Whether a tile is highlighted: on, open, unlocked, or a climate device in any mode but off. */
export function isOn(tile: Tile): boolean {
  if (!tile.entity.available || typeof tile.state !== 'string') return false;
  if (tile.entity.domain === 'climate') return CLIMATE_ON.has(tile.state);
  return tile.state === 'on' || tile.state === 'open' || tile.state === 'unlocked';
}

const ICONS: Record<string, string> = {
  light: '💡',
  switch: '🔌',
  cover: '🪟',
  climate: '🌡️',
  lock: '🔒',
  event: '🔘',
  sensor: '📈',
  contact: '🚪',
  occupancy: '🚶',
  motion: '🚶',
  water_leak: '💧',
  smoke: '🔥',
  temperature: '🌡️',
  humidity: '💦',
  illuminance: '☀️',
  power: '⚡',
  energy: '⚡',
  voltage: '⚡',
  current: '⚡',
  battery: '🔋',
  pressure: '🧭',
  co2: '🫧',
};

export function icon(e: Entity): string {
  return ICONS[e.device_class ?? ''] ?? ICONS[e.domain] ?? '•';
}

/** The Zigbee banner (ux.md §5), or null when Zigbee is ready. */
export function zigbeeBanner(status: string, reason?: string | null): string | null {
  switch (status) {
    case 'ready':
      return null;
    case 'starting':
      return t('zigbee.starting');
  }
  switch (reason) {
    case 'coordinator_not_found':
      return t('zigbee.no_stick');
    case 'coordinator_firmware_too_old':
      return t('zigbee.firmware');
    default:
      return t('zigbee.down');
  }
}

/** A short local date and time, e.g. "10 Dec, 14:05". */
export function when(ts: string): string {
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleString(undefined, {
    day: 'numeric',
    month: 'short',
    hour: '2-digit',
    minute: '2-digit',
  });
}
