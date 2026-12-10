// What the Settings pages say about a device.
import type { Device } from '../api/client';
import type { Entity } from '../home/model.svelte';
import { t } from '../i18n';

export function deviceStatus(d: Device): string {
  switch (d.status) {
    case 'unsupported':
      return t('devices.unsupported');
    case 'interviewing':
      return t('devices.setting_up');
    default:
      return d.available ? t('devices.online') : t('devices.offline');
  }
}

/** "Battery 80%", "Battery", or "Mains". */
export function devicePower(d: Device, entities: readonly Entity[]): string {
  if (d.power_source === 'mains') return t('devices.mains');
  if (d.power_source !== 'battery') return '';
  const b = entities.find((e) => e.domain === 'sensor' && e.device_class === 'battery');
  return typeof b?.state === 'number'
    ? t('devices.battery_pct', { pct: Math.round(b.state) })
    : t('devices.battery');
}

/** Moves the item at `from` one place up (-1) or down (+1). */
export function move<T>(list: readonly T[], from: number, by: -1 | 1): T[] {
  const to = from + by;
  if (to < 0 || to >= list.length) return [...list];
  const out = [...list];
  const [item] = out.splice(from, 1);
  if (item !== undefined) out.splice(to, 0, item);
  return out;
}
