// Lights a door controls (ux.md §3): the automation the entity page saves for
// "on while the door is open, then for a set time", and reading it back.
import type { Automation, AutomationDoc, RuleNode } from '../api/client';
import { seconds } from '../automation/model';

export interface DoorRule {
  door: string;
  light: string;
  /** How long to stay on after closing, e.g. "5m"; "" to turn off at once. */
  hold: string;
  /** Only between sunset and sunrise. */
  dark: boolean;
}

/** What a door can turn on. */
export const DOOR_LIGHTS = ['light', 'switch'];

/** The longest time to stay on, well inside the 24 h a wait may last. */
export const MAX_HOLD_S = 12 * 3600;

/** Whether an entity is a door or window sensor. */
export function isDoor(e: { domain: string; device_class?: string | null }): boolean {
  return e.domain === 'binary_sensor' && e.device_class === 'contact';
}

/** Whether a stay-on time can be saved. */
export function validHold(hold: string): boolean {
  if (hold === '') return true;
  const s = seconds(hold);
  return s !== null && s >= 0 && s <= MAX_HOLD_S;
}

/**
 * The automation for a rule. A light that is already on is left alone. The
 * mode is "restart" so that a light turned off by hand comes on again when
 * the door reopens; after 24 h the light goes off in any case.
 */
export function doorRule(r: DoorRule, name: string): AutomationDoc {
  const until: RuleNode = { type: 'state', entity: r.door, is: 'off' };
  if ((seconds(r.hold) ?? 0) > 0) until.for = r.hold;
  const conditions: RuleNode[] = [{ type: 'state', entity: r.light, is: 'off' }];
  if (r.dark) conditions.push({ type: 'sun', after: 'sunset', before: 'sunrise' });
  return {
    version: 1,
    name: name.slice(0, 100),
    enabled: true,
    mode: 'restart',
    triggers: [{ type: 'state', entity: r.door, to: 'on' }],
    conditions,
    actions: [
      { type: 'command', entity: r.light, command: 'turn_on' },
      { type: 'wait', until, timeout: '24h', on_timeout: 'continue' },
      { type: 'command', entity: r.light, command: 'turn_off' },
    ],
  };
}

/** JSON with sorted keys, to compare documents. */
function canonical(v: unknown): string {
  return JSON.stringify(v, (_, x: unknown) =>
    typeof x === 'object' && x !== null && !Array.isArray(x)
      ? Object.fromEntries(Object.entries(x).sort(([a], [b]) => (a < b ? -1 : 1)))
      : x,
  );
}

/**
 * The rule an automation stands for, or null when it does anything else,
 * for example after a change in the automation editor.
 */
export function parseDoorRule(doc: AutomationDoc): DoorRule | null {
  const door = doc.triggers[0]?.entity;
  const light = doc.actions[0]?.entity;
  if (!door || !light) return null;
  const rule: DoorRule = {
    door,
    light,
    hold: doc.actions[1]?.until?.for ?? '',
    dark: doc.conditions?.length === 2,
  };
  if (!validHold(rule.hold) || !DOOR_LIGHTS.includes(light.split('.')[0] ?? '')) return null;
  const { mode, triggers, conditions, actions } = doorRule(rule, doc.name);
  const same =
    canonical([mode, triggers, conditions, actions]) ===
    canonical([doc.mode, doc.triggers, doc.conditions, doc.actions]);
  return same ? rule : null;
}

/** An automation that is a door rule. */
export interface DoorAutomation {
  automation: Automation;
  rule: DoorRule;
}

/** Every door rule among the automations. */
export function doorRules(list: Iterable<Automation>): DoorAutomation[] {
  const out: DoorAutomation[] = [];
  for (const automation of list) {
    const rule = parseDoorRule(automation.document);
    if (rule) out.push({ automation, rule });
  }
  return out;
}

/** The rules of one door or light. */
export function doorRulesOf(rules: DoorAutomation[], entityId: string): DoorAutomation[] {
  return rules.filter(({ rule }) => rule.door === entityId || rule.light === entityId);
}

/**
 * The lights a door can still take. A light has one door: with two, closing
 * one would turn it off while the other is open.
 */
export function freeLights<E extends { id: string; domain: string }>(
  list: E[],
  rules: DoorAutomation[],
): E[] {
  const taken = new Set(rules.map(({ rule }) => rule.light));
  return list.filter((e) => DOOR_LIGHTS.includes(e.domain) && !taken.has(e.id));
}
