// Hash routes (ux.md §2): every screen has a bookmarkable URL without
// server-side routing, e.g. #/entity/light.0x…_light.

export type SettingsPage =
  | 'index'
  | 'devices'
  | 'rooms'
  | 'history'
  | 'zigbee'
  | 'sensibo'
  | 'activity'
  | 'place'
  | 'access'
  | 'https'
  | 'remote';

/** The three lists of the Automations tab (ux automations mockup). */
export type AutoView = 'automations' | 'scenes' | 'helpers';

export type Route =
  | { name: 'home' }
  | { name: 'automations'; view: AutoView }
  | { name: 'automation'; id: string } // 'new' for a new one
  | { name: 'trace'; id: string }
  | { name: 'scene'; id: string } // 'new' for a new one
  | { name: 'inbox' }
  | { name: 'add' }
  | { name: 'entity'; id: string }
  | { name: 'device'; id: string }
  | { name: 'settings'; page: SettingsPage };

const SETTINGS: readonly SettingsPage[] = [
  'devices',
  'rooms',
  'history',
  'zigbee',
  'sensibo',
  'activity',
  'place',
  'access',
  'https',
  'remote',
];
const VIEWS: readonly AutoView[] = ['scenes', 'helpers'];

/** The route for a location hash. Unknown hashes go Home. */
export function parse(hash: string): Route {
  const parts = hash
    .replace(/^#\/?/, '')
    .split('/')
    .map((p) => {
      try {
        return decodeURIComponent(p);
      } catch {
        return p; // a malformed escape: use it as it is
      }
    });
  const [first, second] = parts;
  switch (first) {
    case 'add':
      return { name: 'add' };
    case 'entity':
      if (second) return { name: 'entity', id: second };
      break;
    case 'device':
      if (second) return { name: 'device', id: second };
      break;
    case 'automations':
      return { name: 'automations', view: VIEWS.find((v) => v === second) ?? 'automations' };
    case 'automation':
      if (second)
        return parts[2] === 'trace'
          ? { name: 'trace', id: second }
          : { name: 'automation', id: second };
      break;
    case 'scene':
      if (second) return { name: 'scene', id: second };
      break;
    case 'inbox':
      return { name: 'inbox' };
    case 'settings': {
      const page = SETTINGS.find((p) => p === second);
      return { name: 'settings', page: page ?? 'index' };
    }
  }
  return { name: 'home' };
}

/** The hash for a route. */
export function href(r: Route): string {
  switch (r.name) {
    case 'home':
      return '#/';
    case 'add':
      return '#/add';
    case 'entity':
      return `#/entity/${encodeURIComponent(r.id)}`;
    case 'device':
      return `#/device/${encodeURIComponent(r.id)}`;
    case 'automations':
      return r.view === 'automations' ? '#/automations' : `#/automations/${r.view}`;
    case 'automation':
      return `#/automation/${encodeURIComponent(r.id)}`;
    case 'trace':
      return `#/automation/${encodeURIComponent(r.id)}/trace`;
    case 'scene':
      return `#/scene/${encodeURIComponent(r.id)}`;
    case 'inbox':
      return '#/inbox';
    case 'settings':
      return r.page === 'index' ? '#/settings' : `#/settings/${r.page}`;
  }
}

/** Whether only an admin can use a screen: it changes the hub (contracts.md §2.8). */
export function adminOnly(r: Route): boolean {
  switch (r.name) {
    case 'add':
    case 'device':
    case 'automation':
    case 'scene':
      return true;
    case 'settings':
      return !['index', 'activity', 'access'].includes(r.page);
    default:
      return false;
  }
}

/** The bottom tab or rail entry a route belongs to. */
export function tab(r: Route): 'home' | 'automations' | 'inbox' | 'settings' {
  switch (r.name) {
    case 'settings':
    case 'device':
      return 'settings';
    case 'automations':
    case 'automation':
    case 'trace':
    case 'scene':
      return 'automations';
    case 'inbox':
      return 'inbox';
    default:
      return 'home';
  }
}
