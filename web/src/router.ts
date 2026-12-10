// Hash routes (ux.md §2): every screen has a bookmarkable URL without
// server-side routing, e.g. #/entity/light.0x…_light.

export type SettingsPage = 'index' | 'devices' | 'rooms' | 'history' | 'zigbee' | 'activity';

export type Route =
  | { name: 'home' }
  | { name: 'add' }
  | { name: 'entity'; id: string }
  | { name: 'device'; id: string }
  | { name: 'settings'; page: SettingsPage };

const SETTINGS: readonly SettingsPage[] = ['devices', 'rooms', 'history', 'zigbee', 'activity'];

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
    case 'settings':
      return r.page === 'index' ? '#/settings' : `#/settings/${r.page}`;
  }
}

/** The bottom tab or rail entry a route belongs to. */
export function tab(r: Route): 'home' | 'settings' {
  return r.name === 'settings' || r.name === 'device' ? 'settings' : 'home';
}
