// The automation editor's document helpers (ux.md §3.1): blank rows for the
// "＋" pickers, durations as number + unit, the cleaning that turns form
// state into a document, and which row an error path belongs to.
import type { AutomationDoc, RuleNode } from '../api/client';
import type { Key } from '../i18n';

export type Block = 'trigger' | 'condition' | 'action';

/** One entry of an "＋ Add" picker. */
export interface Kind {
  id: string;
  icon: string;
  label: Key;
  hint?: Key;
}

export const TRIGGER_KINDS: Kind[] = [
  { id: 'state', icon: '🔄', label: 'auto.kind.t_state', hint: 'auto.kind.t_state_hint' },
  { id: 'event', icon: '🔘', label: 'auto.kind.t_event' },
  { id: 'time', icon: '🕒', label: 'auto.kind.t_time' },
  { id: 'sun', icon: '🌅', label: 'auto.kind.t_sun' },
  { id: 'numeric', icon: '📈', label: 'auto.kind.t_numeric', hint: 'auto.kind.t_numeric_hint' },
];

export const CONDITION_KINDS: Kind[] = [
  { id: 'state', icon: '🔄', label: 'auto.kind.c_state' },
  { id: 'numeric', icon: '📈', label: 'auto.kind.c_numeric' },
  { id: 'time', icon: '🕒', label: 'auto.kind.c_time' },
  { id: 'sun', icon: '🌙', label: 'auto.kind.c_sun' },
  { id: 'and', icon: '∧', label: 'auto.kind.c_and' },
  { id: 'or', icon: '∨', label: 'auto.kind.c_or' },
  { id: 'not', icon: '¬', label: 'auto.kind.c_not' },
];

export const ACTION_KINDS: Kind[] = [
  { id: 'command', icon: '💡', label: 'auto.kind.a_command', hint: 'auto.kind.a_command_hint' },
  { id: 'scene', icon: '🎬', label: 'auto.kind.a_scene' },
  { id: 'delay', icon: '⏱', label: 'auto.kind.a_delay', hint: 'auto.kind.a_delay_hint' },
  { id: 'wait', icon: '⏳', label: 'auto.kind.a_wait', hint: 'auto.kind.a_wait_hint' },
  { id: 'notify', icon: '✉', label: 'auto.kind.a_notify' },
  { id: 'if', icon: '🔀', label: 'auto.kind.a_if' },
  { id: 'helper', icon: '👤', label: 'auto.kind.a_helper', hint: 'auto.kind.a_helper_hint' },
];

/** The row icon for a node. */
export function iconOf(block: Block, n: RuleNode): string {
  const kinds =
    block === 'trigger' ? TRIGGER_KINDS : block === 'condition' ? CONDITION_KINDS : ACTION_KINDS;
  if (block === 'action' && n.type === 'command' && /^(toggle|timer)\./.test(n.entity ?? '')) {
    return '👤';
  }
  return kinds.find((k) => k.id === n.type)?.icon ?? '•';
}

/** A new row of a kind, with sensible defaults. `first` picks a default entity or scene. */
export function blank(block: Block, kind: string, first = ''): RuleNode {
  if (block === 'trigger') {
    switch (kind) {
      case 'time':
        return { type: 'time', at: '07:00' };
      case 'sun':
        return { type: 'sun', event: 'sunset' };
      case 'numeric':
        return { type: 'numeric', entity: first };
      case 'event':
        return { type: 'event', entity: first };
      default:
        return { type: 'state', entity: first, to: 'on' };
    }
  }
  if (block === 'condition') {
    switch (kind) {
      case 'numeric':
        return { type: 'numeric', entity: first };
      case 'time':
        return { type: 'time', after: '22:00', before: '06:00' };
      case 'sun':
        return { type: 'sun', after: 'sunset', before: 'sunrise' };
      case 'and':
      case 'or':
      case 'not':
        return { type: kind, conditions: [] };
      default:
        return { type: 'state', entity: first, is: 'on' };
    }
  }
  switch (kind) {
    case 'scene':
      return { type: 'scene', scene: first };
    case 'delay':
      return { type: 'delay', duration: '5m' };
    case 'wait':
      return {
        type: 'wait',
        until: { type: 'state', entity: first, is: 'on' },
        timeout: '1h',
        on_timeout: 'stop',
      };
    case 'notify':
      return { type: 'notify', title: '' };
    case 'if':
      return { type: 'if', conditions: [], then: [] };
    default: // command, helper
      return {
        type: 'command',
        entity: first,
        command: first.startsWith('timer.') ? 'start' : 'turn_on',
      };
  }
}

/** A new, empty automation. */
export function newAutomation(name: string): AutomationDoc {
  return {
    version: 1,
    name,
    enabled: true,
    mode: 'single',
    triggers: [],
    conditions: [],
    actions: [],
  };
}

export type Unit = 'h' | 'm' | 's';

/** "90m" → { n: 90, unit: 'm' }; a mixed one like "1h30m" goes to its smallest unit. */
export function splitDuration(d: string | undefined): { n: number; unit: Unit } | null {
  const secs = seconds(d);
  if (secs === null) return null;
  if (secs % 3600 === 0 && secs > 0) return { n: secs / 3600, unit: 'h' };
  if (secs % 60 === 0) return { n: secs / 60, unit: 'm' };
  return { n: secs, unit: 's' };
}

/** A duration ("1h30m", "-30m") in seconds, or null if it isn't one. */
export function seconds(d: string | undefined): number | null {
  const m = /^(-)?(?=\d)(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/.exec(d ?? '');
  if (!m) return null;
  const s = Number(m[2] ?? 0) * 3600 + Number(m[3] ?? 0) * 60 + Number(m[4] ?? 0);
  return m[1] ? -s : s;
}

/** A duration string for a number and unit; empty if n isn't a number. */
export function joinDuration(n: number | null | undefined, unit: Unit, signed = false): string {
  if (typeof n !== 'number' || !Number.isFinite(n)) return '';
  const whole = Math.trunc(n);
  if (whole < 0 && !signed) return '';
  return `${whole < 0 ? '-' : ''}${String(Math.abs(whole))}${unit}`;
}

const DROP_EMPTY = new Set(['weekdays', 'else', 'params']);

function cleanNode(n: RuleNode): RuleNode {
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(n)) {
    if (v === '' || v === null || v === undefined) continue;
    if (typeof v === 'number' && !Number.isFinite(v)) continue;
    if (Array.isArray(v)) {
      if (v.length === 0 && DROP_EMPTY.has(k)) continue;
      out[k] = v.map((x: unknown) => (isNode(x) ? cleanNode(x) : x));
    } else if (isNode(v)) {
      out[k] = cleanNode(v);
    } else if (typeof v === 'object') {
      const o = Object.fromEntries(
        Object.entries(v as Record<string, unknown>).filter(
          ([, x]) => x !== '' && x !== null && x !== undefined,
        ),
      );
      if (Object.keys(o).length > 0 || !DROP_EMPTY.has(k)) out[k] = o;
    } else {
      out[k] = v;
    }
  }
  return out as unknown as RuleNode;
}

function isNode(v: unknown): v is RuleNode {
  return typeof v === 'object' && v !== null && !Array.isArray(v) && 'type' in v;
}

/**
 * The document to validate or save: empty optional fields are left out
 * (a cleared "for" means no "for"), and so is an empty top-level "Only if".
 */
export function clean(doc: AutomationDoc): AutomationDoc {
  const out: AutomationDoc = {
    version: 1,
    name: doc.name.trim(),
    enabled: doc.enabled,
    mode: doc.mode,
    triggers: doc.triggers.map(cleanNode),
    actions: doc.actions.map(cleanNode),
  };
  if (doc.description?.trim()) out.description = doc.description.trim();
  if (doc.conditions && doc.conditions.length > 0) out.conditions = doc.conditions.map(cleanNode);
  return out;
}

const LISTS = new Set(['triggers', 'conditions', 'actions', 'then', 'else']);

/**
 * The editor row an error path belongs to: "/actions/1/then/0/entity" →
 * "/actions/1/then/0". A wait's "until" belongs to the wait. "" for errors
 * on the automation itself (e.g. "/name").
 */
export function rowOf(path: string): string {
  const segs = path.replace(/^\/?/, '').split('/');
  let row = '';
  for (let i = 0; i + 1 < segs.length; i++) {
    const seg = segs[i] ?? '';
    if (seg === 'until') break;
    if (LISTS.has(seg) && /^\d+$/.test(segs[i + 1] ?? '')) {
      row = '/' + segs.slice(0, i + 2).join('/');
      i++;
    }
  }
  return row;
}

/** Whether a document names an entity anywhere (FR-24). */
export function usesEntity(doc: unknown, id: string): boolean {
  if (Array.isArray(doc)) return doc.some((x) => usesEntity(x, id));
  if (typeof doc !== 'object' || doc === null) return false;
  for (const [k, v] of Object.entries(doc)) {
    if (k === 'entity' && v === id) return true;
    if (typeof v === 'object' && usesEntity(v, id)) return true;
  }
  return false;
}

/** The commands a domain takes (entity-model §4), in picker order. */
export function commandsFor(domain: string): string[] {
  switch (domain) {
    case 'light':
    case 'switch':
    case 'toggle':
      return ['turn_on', 'turn_off', 'toggle'];
    case 'cover':
      return ['open', 'close', 'stop', 'set_position'];
    case 'climate':
      return ['set_temperature', 'set_mode'];
    case 'lock':
      return ['lock', 'unlock'];
    case 'timer':
      return ['start', 'pause', 'cancel'];
    default:
      return [];
  }
}

/** Domains a "Control a device" action can target. */
export const CONTROLLABLE = ['light', 'switch', 'cover', 'climate', 'lock', 'toggle', 'timer'];

/** The states a state trigger or condition can pick for a domain. */
export function statesFor(domain: string): string[] {
  switch (domain) {
    case 'light':
    case 'switch':
    case 'toggle':
    case 'binary_sensor':
      return ['on', 'off'];
    case 'cover':
      return ['open', 'closed', 'opening', 'closing'];
    case 'lock':
      return ['locked', 'unlocked', 'jammed'];
    case 'climate':
      return ['off', 'heat', 'cool', 'auto', 'dry', 'fan_only'];
    case 'timer':
      return ['idle', 'active', 'paused'];
    default:
      return [];
  }
}

/** The "Needs attention" test of the list: broken references or a failed last run. */
export function needsAttention(a: { problems: unknown[]; last_result?: string | null }): boolean {
  return (
    a.problems.length > 0 ||
    a.last_result === 'stopped_on_error' ||
    a.last_result === 'disabled_by_loop_protection'
  );
}

/** A helper slug from its name: "Guest mode" → "guest_mode". */
export function slugOf(name: string): string {
  return name
    .toLowerCase()
    .normalize('NFKD')
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^_+|_+$/g, '')
    .slice(0, 50)
    .replace(/_+$/, '');
}
