import { describe, expect, it } from 'vitest';
import { href, parse, tab, type Route } from './router';

describe('router', () => {
  it('parses every route', () => {
    expect(parse('')).toEqual({ name: 'home' });
    expect(parse('#/')).toEqual({ name: 'home' });
    expect(parse('#/add')).toEqual({ name: 'add' });
    expect(parse('#/entity/light.0x1_light')).toEqual({ name: 'entity', id: 'light.0x1_light' });
    expect(parse('#/device/0xabc')).toEqual({ name: 'device', id: '0xabc' });
    expect(parse('#/settings')).toEqual({ name: 'settings', page: 'index' });
    expect(parse('#/settings/rooms')).toEqual({ name: 'settings', page: 'rooms' });
    expect(parse('#/settings/nope')).toEqual({ name: 'settings', page: 'index' });
    expect(parse('#/entity')).toEqual({ name: 'home' });
    expect(parse('#/nope')).toEqual({ name: 'home' });
    expect(parse('#/entity/%E0%A4%A')).toEqual({ name: 'entity', id: '%E0%A4%A' });
  });

  it('round-trips hrefs', () => {
    const routes: Route[] = [
      { name: 'home' },
      { name: 'add' },
      { name: 'entity', id: 'sensor.0x1 temp/x' },
      { name: 'device', id: '0x1' },
      { name: 'settings', page: 'index' },
      { name: 'settings', page: 'activity' },
    ];
    for (const r of routes) expect(parse(href(r))).toEqual(r);
  });

  it('maps routes to tabs', () => {
    expect(tab({ name: 'entity', id: 'x' })).toBe('home');
    expect(tab({ name: 'device', id: 'x' })).toBe('settings');
    expect(tab({ name: 'settings', page: 'rooms' })).toBe('settings');
  });
});
