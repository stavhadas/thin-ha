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

export function stateText(tile: Tile): string {
  const e = tile.entity;
  if (!e.available) return t('state.unavailable');
  if (e.domain === 'sensor' && typeof tile.state === 'number') {
    const unit = e.attributes.unit;
    return t('state.measurement', {
      value: tile.state,
      unit: typeof unit === 'string' ? unit : '',
    }).trim();
  }
  if (tile.state !== 'on' && tile.state !== 'off') return t('state.unknown');
  const on = tile.state === 'on';
  if (e.domain === 'binary_sensor') {
    const words = BINARY[e.device_class ?? ''] ?? ['state.on', 'state.off'];
    return t(on ? words[0] : words[1]);
  }
  const pct = e.attributes.brightness_pct;
  if (on && e.domain === 'light' && typeof pct === 'number' && !tile.pending) {
    return t('state.on_brightness', { pct });
  }
  return t(on ? 'state.on' : 'state.off');
}

const ICONS: Record<string, string> = {
  light: '💡',
  switch: '🔌',
  contact: '🚪',
  occupancy: '🚶',
  motion: '🚶',
  water_leak: '💧',
  smoke: '🔥',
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
