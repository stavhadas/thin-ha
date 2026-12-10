// Linked devices (rule-format §11): the document edits the entity page makes
// and the words for button presses.
import type { Link, LinkDoc } from '../api/client';
import { t } from '../i18n';
import { eventWord } from '../home/text';

/** Domains a link keeps in sync. */
export const LINKABLE = ['light', 'switch', 'toggle'];

type Button = NonNullable<LinkDoc['buttons']>[number];

/** The link an entity is a member of. */
export function linkOf(links: Iterable<Link>, entityId: string): Link | undefined {
  for (const l of links) if (l.document.entities.includes(entityId)) return l;
  return undefined;
}

/** The links a button's presses drive, with the press. */
export function pressesOf(
  links: Iterable<Link>,
  buttonId: string,
): { link: Link; eventType: string }[] {
  const out: { link: Link; eventType: string }[] = [];
  for (const l of links) {
    for (const b of l.document.buttons ?? []) {
      if (b.entity === buttonId) out.push({ link: l, eventType: b.event_type });
    }
  }
  return out;
}

/** A link needs two members: two devices, or a device and a button. */
function valid(doc: LinkDoc): LinkDoc | null {
  const members = doc.entities.length + (doc.buttons?.length ?? 0);
  return doc.entities.length > 0 && members >= 2 ? doc : null;
}

/** A new link document. */
export function newLink(name: string, entities: string[], buttons: Button[] = []): LinkDoc {
  return { version: 1, name: name.slice(0, 100), entities, buttons };
}

/** doc with one more device. */
export function withEntity(doc: LinkDoc, id: string): LinkDoc {
  return doc.entities.includes(id) ? doc : { ...doc, entities: [...doc.entities, id] };
}

/** doc with one more button press. */
export function withButton(doc: LinkDoc, b: Button): LinkDoc {
  const buttons = doc.buttons ?? [];
  if (buttons.some((x) => x.entity === b.entity && x.event_type === b.event_type)) return doc;
  return { ...doc, buttons: [...buttons, b] };
}

/** doc without a device; null when what is left can't be a link. */
export function withoutEntity(doc: LinkDoc, id: string): LinkDoc | null {
  return valid({ ...doc, entities: doc.entities.filter((e) => e !== id) });
}

/** doc without one button press; null when what is left can't be a link. */
export function withoutButton(doc: LinkDoc, b: Button): LinkDoc | null {
  const buttons = (doc.buttons ?? []).filter(
    (x) => !(x.entity === b.entity && x.event_type === b.event_type),
  );
  return valid({ ...doc, buttons });
}

/** "Button 1 · Single press" for 1_single; the press alone for single. */
export function pressWord(type: string): string {
  const m = /^(\d+)_(.+)$/.exec(type);
  if (!m) return eventWord(type);
  return t('links.button_press', { n: m[1] ?? '', press: eventWord(m[2]) });
}

/** Entities by name, grouped by room in the rooms' order; the rest last. */
export function byRoom<E extends { name: string; area_id?: string | null }>(
  list: E[],
  areas: { id: string; name: string }[],
  unassigned: string,
): { room: string; items: E[] }[] {
  const groups = new Map<string, E[]>();
  const known = new Set(areas.map((a) => a.id));
  for (const e of [...list].sort((a, b) => a.name.localeCompare(b.name))) {
    const key = e.area_id && known.has(e.area_id) ? e.area_id : '';
    groups.set(key, [...(groups.get(key) ?? []), e]);
  }
  const out: { room: string; items: E[] }[] = [];
  for (const a of areas) {
    const items = groups.get(a.id);
    if (items) out.push({ room: a.name, items });
  }
  const rest = groups.get('');
  if (rest) out.push({ room: unassigned, items: rest });
  return out;
}
