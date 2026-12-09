// The i18n catalogue (FE-5). Every user-visible string comes from here; v1 ships English only.
import en from './en.json';

type Catalogue = { [key: string]: string | Catalogue };

// Key is every dotted path to a leaf string, e.g. "app.name".
type Leaves<T> = {
  [K in keyof T & string]: T[K] extends string ? K : `${K}.${Leaves<T[K]>}`;
}[keyof T & string];

export type Key = Leaves<typeof en>;
export type Params = Record<string, string | number>;

/** Look up `key` in `cat` and fill `{name}` placeholders from `params`. A missing key returns the key itself. */
export function translate(cat: Catalogue, key: string, params: Params = {}): string {
  let node: string | Catalogue | undefined = cat;
  for (const part of key.split('.')) {
    node = typeof node === 'object' ? node[part] : undefined;
  }
  if (typeof node !== 'string') return key;
  return node.replace(/\{(\w+)\}/g, (match, name: string) =>
    name in params ? String(params[name]) : match,
  );
}

/** Translate `key` with the active catalogue. */
export function t(key: Key, params?: Params): string {
  return translate(en, key, params);
}

/** The message for an API error code (ux.md §5: never raw codes). */
export function errorText(code: string): string {
  const key = `errors.${code}`;
  const text = translate(en, key);
  return text === key ? t('errors.internal') : text;
}
