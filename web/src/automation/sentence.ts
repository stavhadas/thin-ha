// One sentence per trigger, condition and action (ux.md §3.1). The list,
// the editor and the trace all use these, so a row reads the same
// everywhere.
import type { AutomationDoc, RuleNode } from '../api/client';
import type { Entity } from '../home/model.svelte';
import { measurement, valueWord } from '../home/text';
import { pressWord } from '../entity/links';
import { t } from '../i18n';
import { seconds } from './model';

/** What sentences look names up in. */
export interface Names {
  entity(id: string): Entity | undefined;
  scene(id: string): string | undefined;
}

const DAYS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'] as const;

/** "1 h 30 min" for "1h30m"; the raw text if it isn't a duration. */
export function durationText(d: string | undefined): string {
  const total = seconds(d);
  if (total === null) return d ?? '';
  const abs = Math.abs(total);
  const parts: string[] = [];
  const h = Math.floor(abs / 3600);
  const m = Math.floor((abs % 3600) / 60);
  const s = abs % 60;
  if (h) parts.push(t('auto.dur.h', { n: h }));
  if (m) parts.push(t('auto.dur.m', { n: m }));
  if (s || parts.length === 0) parts.push(t('auto.dur.s', { n: s }));
  return parts.join(' ');
}

/** "every day", "weekdays", "weekends" or "Mon, Wed". */
export function daysText(days: readonly string[] | undefined): string {
  const set = new Set(days ?? []);
  if (set.size === 0 || set.size === 7) return t('auto.days.every');
  const weekdays = DAYS.slice(0, 5).every((d) => set.has(d)) && set.size === 5;
  if (weekdays) return t('auto.days.weekdays');
  if (set.size === 2 && set.has('sat') && set.has('sun')) return t('auto.days.weekends');
  return DAYS.filter((d) => set.has(d))
    .map((d) => t(`auto.days.${d}` as const))
    .join(', ');
}

function lower(s: string): string {
  return s.toLocaleLowerCase();
}

function entityName(n: Names, id: string | undefined): string {
  if (!id) return t('auto.s.no_entity');
  return n.entity(id)?.name ?? id;
}

function values(n: Names, id: string | undefined, v: RuleNode['to']): string {
  const e = id ? n.entity(id) : undefined;
  const list = Array.isArray(v) ? v : [v ?? ''];
  return list.map((x) => lower(valueWord(e, x))).join(t('auto.s.or'));
}

function num(n: Names, id: string | undefined, v: number): string {
  const unit = id ? n.entity(id)?.attributes.unit : undefined;
  return measurement(v, unit);
}

function range(n: Names, node: RuleNode, prefix: 'above' | 'below' | 'between'): string {
  const name = entityName(n, node.entity);
  const of = node.attribute ? t('auto.s.attr', { attribute: node.attribute, entity: name }) : name;
  const lo = node.above;
  const hi = node.below;
  if (typeof lo === 'number' && typeof hi === 'number') {
    return t(prefix === 'between' ? 'auto.s.c_between_num' : 'auto.s.t_between', {
      entity: of,
      above: num(n, node.entity, lo),
      below: num(n, node.entity, hi),
    });
  }
  if (typeof hi === 'number') {
    return t(prefix === 'between' ? 'auto.s.c_below' : 'auto.s.t_below', {
      entity: of,
      below: num(n, node.entity, hi),
    });
  }
  return t(prefix === 'between' ? 'auto.s.c_above' : 'auto.s.t_above', {
    entity: of,
    above: typeof lo === 'number' ? num(n, node.entity, lo) : '…',
  });
}

function withFor(s: string, d: string | undefined): string {
  return d ? t('auto.s.for', { what: s, duration: durationText(d) }) : s;
}

/** "sunset", "30 min before sunset". */
function sunPoint(event: string | undefined, offset: string | undefined): string {
  const word = event === 'sunrise' ? t('auto.s.sunrise') : t('auto.s.sunset');
  const secs = seconds(offset);
  if (!secs) return word;
  return t(secs < 0 ? 'auto.s.before_sun' : 'auto.s.after_sun', {
    duration: durationText(offset?.replace('-', '')),
    sun: word,
  });
}

function capital(s: string): string {
  return s.charAt(0).toLocaleUpperCase() + s.slice(1);
}

export function triggerText(n: Names, node: RuleNode): string {
  switch (node.type) {
    case 'state': {
      const name = entityName(n, node.entity);
      const of = node.attribute
        ? t('auto.s.attr', { attribute: node.attribute, entity: name })
        : name;
      let s: string;
      if (node.to !== undefined && node.from !== undefined) {
        s = t('auto.s.t_from_to', {
          entity: of,
          from: values(n, node.entity, node.from),
          to: values(n, node.entity, node.to),
        });
      } else if (node.to !== undefined) {
        s = t('auto.s.t_to', { entity: of, to: values(n, node.entity, node.to) });
      } else if (node.from !== undefined) {
        s = t('auto.s.t_from', { entity: of, from: values(n, node.entity, node.from) });
      } else {
        s = t('auto.s.t_changes', { entity: of });
      }
      return withFor(s, node.for);
    }
    case 'event': {
      const name = entityName(n, node.entity);
      const types = Array.isArray(node.event_type)
        ? node.event_type
        : node.event_type
          ? [node.event_type]
          : [];
      if (types.length === 0) return t('auto.s.t_pressed', { entity: name });
      return t('auto.s.t_press', {
        entity: name,
        press: types.map((x) => lower(pressWord(x))).join(t('auto.s.or')),
      });
    }
    case 'time':
      return node.weekdays?.length
        ? t('auto.s.t_time_days', { at: node.at ?? '', days: daysText(node.weekdays) })
        : t('auto.s.t_time', { at: node.at ?? '' });
    case 'sun':
      return seconds(node.offset)
        ? capital(sunPoint(node.event, node.offset))
        : t('auto.s.t_time', { at: sunPoint(node.event, undefined) });
    case 'numeric':
      return withFor(range(n, node, 'above'), node.for);
    default:
      return node.type;
  }
}

export function conditionText(n: Names, node: RuleNode): string {
  switch (node.type) {
    case 'state': {
      const name = entityName(n, node.entity);
      const of = node.attribute
        ? t('auto.s.attr', { attribute: node.attribute, entity: name })
        : name;
      return withFor(
        t('auto.s.c_is', { entity: of, is: values(n, node.entity, node.is) }),
        node.for,
      );
    }
    case 'numeric':
      return range(n, node, 'between');
    case 'time': {
      let s: string;
      if (node.after && node.before) s = t('auto.s.c_between', { a: node.after, b: node.before });
      else if (node.after) s = t('auto.s.c_after', { a: node.after });
      else if (node.before) s = t('auto.s.c_before', { b: node.before });
      else return capital(daysText(node.weekdays));
      return node.weekdays?.length
        ? t('auto.s.on_days', { what: s, days: daysText(node.weekdays) })
        : s;
    }
    case 'sun': {
      const a = node.after ? sunPoint(node.after, node.after_offset) : '';
      const b = node.before ? sunPoint(node.before, node.before_offset) : '';
      if (a && b) return t('auto.s.c_between', { a, b });
      if (a) return t('auto.s.c_after', { a });
      return t('auto.s.c_before', { b });
    }
    case 'and':
      return t('auto.s.c_and', { n: node.conditions?.length ?? 0 });
    case 'or':
      return t('auto.s.c_or', { n: node.conditions?.length ?? 0 });
    case 'not':
      return t('auto.s.c_not', { n: node.conditions?.length ?? 0 });
    default:
      return node.type;
  }
}

/** A number parameter, or "…" while it isn't filled in. */
function shown(v: unknown): string {
  return typeof v === 'number' ? String(v) : '…';
}

function commandText(n: Names, node: RuleNode): string {
  const name = entityName(n, node.entity);
  const p = node.params ?? {};
  switch (node.command) {
    case 'turn_on':
      return typeof p.brightness_pct === 'number'
        ? t('auto.s.a_turn_on_pct', { entity: name, pct: p.brightness_pct })
        : t('auto.s.a_turn_on', { entity: name });
    case 'turn_off':
      return t('auto.s.a_turn_off', { entity: name });
    case 'toggle':
      return t('auto.s.a_toggle', { entity: name });
    case 'open':
      return t('auto.s.a_open', { entity: name });
    case 'close':
      return t('auto.s.a_close', { entity: name });
    case 'stop':
      return t('auto.s.a_stop', { entity: name });
    case 'set_position':
      return t('auto.s.a_position', { entity: name, pct: shown(p.position) });
    case 'set_temperature':
      return t('auto.s.a_temperature', { entity: name, value: shown(p.temperature) });
    case 'set_mode':
      return t('auto.s.a_mode', {
        entity: name,
        mode: lower(valueWord(undefined, typeof p.mode === 'string' ? p.mode : '…')),
      });
    case 'lock':
      return t('auto.s.a_lock', { entity: name });
    case 'unlock':
      return t('auto.s.a_unlock', { entity: name });
    case 'start':
      return typeof p.duration === 'string'
        ? t('auto.s.a_start_for', { entity: name, duration: durationText(p.duration) })
        : t('auto.s.a_start', { entity: name });
    case 'pause':
      return t('auto.s.a_pause', { entity: name });
    case 'cancel':
      return t('auto.s.a_cancel', { entity: name });
    default:
      return t('auto.s.a_other', { entity: name, command: node.command ?? '' });
  }
}

export function actionText(n: Names, node: RuleNode): string {
  switch (node.type) {
    case 'command':
      return commandText(n, node);
    case 'scene':
      return t('auto.s.a_scene', {
        scene: node.scene ? (n.scene(node.scene) ?? node.scene) : t('auto.s.no_scene'),
      });
    case 'delay':
      return t('auto.s.a_delay', { duration: durationText(node.duration) });
    case 'wait':
      return t(node.on_timeout === 'continue' ? 'auto.s.a_wait_continue' : 'auto.s.a_wait_stop', {
        until: node.until ? lowerFirst(conditionText(n, node.until)) : '…',
        duration: durationText(node.timeout),
      });
    case 'notify':
      return t('auto.s.a_notify', { title: node.title || '…' });
    case 'if': {
      const conds = (node.conditions ?? []).map((c) => lowerFirst(conditionText(n, c)));
      return t('auto.s.a_if', { conditions: conds.length ? conds.join(t('auto.s.and')) : '…' });
    }
    default:
      return node.type;
  }
}

/** Lower-cases a sentence that starts with one of our words, not a name the user gave. */
function lowerFirst(s: string): string {
  return /^(Between|After|Before|All|Any|None|Every|Weekdays|Weekends) /.test(s)
    ? s.charAt(0).toLocaleLowerCase() + s.slice(1)
    : s;
}

/** The list's one-line summary: "When … → …". */
export function summary(n: Names, doc: AutomationDoc): string {
  const first = doc.triggers[0];
  const act = doc.actions[0];
  const when = first
    ? withMore(triggerText(n, first), doc.triggers.length - 1)
    : t('auto.s.no_trigger');
  const then = act ? withMore(actionText(n, act), doc.actions.length - 1) : t('auto.s.no_action');
  return t('auto.s.summary', { when, then });
}

function withMore(s: string, more: number): string {
  return more > 0 ? t('auto.s.more', { what: s, n: more }) : s;
}
