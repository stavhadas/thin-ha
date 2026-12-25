import { describe, expect, it } from 'vitest';
import { adminOnly, href, parse, tab, type Route } from './router';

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
    expect(parse('#/automations')).toEqual({ name: 'automations', view: 'automations' });
    expect(parse('#/automations/nope')).toEqual({ name: 'automations', view: 'automations' });
    expect(parse('#/automation')).toEqual({ name: 'home' });
    expect(parse('#/scene')).toEqual({ name: 'home' });
  });

  it('round-trips hrefs', () => {
    const routes: Route[] = [
      { name: 'home' },
      { name: 'add' },
      { name: 'entity', id: 'sensor.0x1 temp/x' },
      { name: 'device', id: '0x1' },
      { name: 'settings', page: 'index' },
      { name: 'settings', page: 'activity' },
      { name: 'settings', page: 'place' },
      { name: 'settings', page: 'access' },
      { name: 'settings', page: 'https' },
      { name: 'settings', page: 'remote' },
      { name: 'automations', view: 'automations' },
      { name: 'automations', view: 'scenes' },
      { name: 'automations', view: 'helpers' },
      { name: 'automation', id: 'new' },
      { name: 'automation', id: 'aut_1' },
      { name: 'trace', id: 'aut_1' },
      { name: 'scene', id: 'scn_1' },
      { name: 'inbox' },
    ];
    for (const r of routes) expect(parse(href(r))).toEqual(r);
  });

  it('knows what only admins open', () => {
    const open = (hash: string) => !adminOnly(parse(hash));
    for (const h of ['#/', '#/entity/x', '#/automations', '#/automation/a/trace', '#/inbox'])
      expect(open(h), h).toBe(true);
    for (const h of ['#/settings', '#/settings/activity', '#/settings/access'])
      expect(open(h), h).toBe(true);
    for (const h of ['#/add', '#/device/x', '#/automation/a', '#/scene/s', '#/settings/rooms'])
      expect(open(h), h).toBe(false);
    expect(open('#/settings/https')).toBe(false);
  });

  it('maps routes to tabs', () => {
    expect(tab({ name: 'entity', id: 'x' })).toBe('home');
    expect(tab({ name: 'device', id: 'x' })).toBe('settings');
    expect(tab({ name: 'settings', page: 'rooms' })).toBe('settings');
    expect(tab({ name: 'trace', id: 'x' })).toBe('automations');
    expect(tab({ name: 'scene', id: 'x' })).toBe('automations');
    expect(tab({ name: 'inbox' })).toBe('inbox');
  });
});
