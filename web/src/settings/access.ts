// What Users & access says about people and their devices.
import { t } from '../i18n';

/** The shortest password the hub takes (api/openapi.yaml, UserCreate). */
export const MIN_PASSWORD = 10;

/** A username made from a name: lower case, only what the hub allows. */
export function suggestUsername(name: string): string {
  return name
    .normalize('NFD')
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, '')
    .slice(0, 64);
}

const first = (ua: string, list: readonly [RegExp, string][]): string =>
  list.find(([re]) => re.test(ua))?.[1] ?? '';

// Order matters: most browsers also claim to be the ones below them.
const BROWSERS: readonly [RegExp, string][] = [
  [/Edg(e|A|iOS)?\//, 'Edge'],
  [/SamsungBrowser\//, 'Samsung Internet'],
  [/OPR\//, 'Opera'],
  [/Firefox\/|FxiOS\//, 'Firefox'],
  [/Chrome\/|CriOS\//, 'Chrome'],
  [/Safari\//, 'Safari'],
];
const SYSTEMS: readonly [RegExp, string][] = [
  [/iPhone/, 'iPhone'],
  [/iPad/, 'iPad'],
  [/Android/, 'Android'],
  [/Windows/, 'Windows'],
  [/Macintosh|Mac OS X/, 'Mac'],
  [/Linux|CrOS/, 'Linux'],
];

/** "Chrome, Android" for a User-Agent, or "Unknown device". */
export function deviceText(ua: string | undefined): string {
  const parts = [first(ua ?? '', BROWSERS), first(ua ?? '', SYSTEMS)].filter(Boolean);
  return parts.length ? parts.join(', ') : t('access.unknown_device');
}
