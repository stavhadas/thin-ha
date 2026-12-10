import { describe, expect, it } from 'vitest';
import type { Device } from '../api/client';
import type { Entity } from '../home/model.svelte';
import { devicePower, deviceStatus, move } from './text';

const dev = (over: Partial<Device>): Device => ({
  id: '0x1',
  adapter: 'zigbee',
  name: 'D',
  area_id: null,
  power_source: 'mains',
  status: 'ready',
  available: true,
  ...over,
});

describe('settings text', () => {
  it('says a device status', () => {
    expect(deviceStatus(dev({}))).toBe('Online');
    expect(deviceStatus(dev({ available: false }))).toBe('⚠ Offline');
    expect(deviceStatus(dev({ status: 'unsupported' }))).toBe('Not supported');
    expect(deviceStatus(dev({ status: 'interviewing' }))).toBe('Setting up…');
  });

  it('says how a device is powered', () => {
    const battery = {
      domain: 'sensor',
      device_class: 'battery',
      state: 79.6,
    } as unknown as Entity;
    expect(devicePower(dev({}), [])).toBe('Mains');
    expect(devicePower(dev({ power_source: 'battery' }), [battery])).toBe('Battery 80%');
    expect(devicePower(dev({ power_source: 'battery' }), [])).toBe('Battery');
    expect(devicePower(dev({ power_source: 'unknown' }), [])).toBe('');
  });

  it('moves list items', () => {
    expect(move(['a', 'b', 'c'], 1, -1)).toEqual(['b', 'a', 'c']);
    expect(move(['a', 'b', 'c'], 1, 1)).toEqual(['a', 'c', 'b']);
    expect(move(['a', 'b'], 0, -1)).toEqual(['a', 'b']);
    expect(move(['a', 'b'], 1, 1)).toEqual(['a', 'b']);
  });
});
