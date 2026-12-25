import { describe, expect, it } from 'vitest';
import type { Automation, AutomationDoc } from '../api/client';
import {
  doorRule,
  doorRules,
  doorRulesOf,
  freeLights,
  isDoor,
  parseDoorRule,
  validHold,
} from './door';

const base = { door: 'binary_sensor.d', light: 'light.l', hold: '5m', dark: false };

const record = (id: string, document: AutomationDoc): Automation => ({
  id,
  document,
  problems: [],
  running: false,
  created_at: '2027-01-01T00:00:00.000Z',
  updated_at: '2027-01-01T00:00:00.000Z',
});

describe('door rules', () => {
  it('writes the automation', () => {
    expect(doorRule({ ...base, dark: true }, 'Door → Lamp')).toEqual({
      version: 1,
      name: 'Door → Lamp',
      enabled: true,
      mode: 'restart',
      triggers: [{ type: 'state', entity: 'binary_sensor.d', to: 'on' }],
      conditions: [
        { type: 'state', entity: 'light.l', is: 'off' },
        { type: 'sun', after: 'sunset', before: 'sunrise' },
      ],
      actions: [
        { type: 'command', entity: 'light.l', command: 'turn_on' },
        {
          type: 'wait',
          until: { type: 'state', entity: 'binary_sensor.d', is: 'off', for: '5m' },
          timeout: '24h',
          on_timeout: 'continue',
        },
        { type: 'command', entity: 'light.l', command: 'turn_off' },
      ],
    });
  });

  it('reads back what it wrote, in any key order', () => {
    for (const r of [base, { ...base, dark: true }, { ...base, hold: '' }]) {
      expect(parseDoorRule(doorRule(r, 'x'))).toEqual(r);
    }
    expect(doorRule({ ...base, hold: '0m' }, 'x')).toEqual(doorRule({ ...base, hold: '' }, 'x'));
    const doc = doorRule(base, 'x');
    doc.triggers = [{ to: 'on', entity: base.door, type: 'state' }];
    expect(parseDoorRule({ ...doc, name: 'renamed', enabled: false })).toEqual(base);
  });

  it('ignores automations that do anything else', () => {
    const doc = doorRule(base, 'x');
    expect(parseDoorRule({ ...doc, mode: 'single' })).toBeNull();
    expect(parseDoorRule({ ...doc, conditions: [] })).toBeNull();
    expect(parseDoorRule({ ...doc, triggers: [{ type: 'time', at: '07:00' }] })).toBeNull();
    expect(
      parseDoorRule({ ...doc, actions: [...doc.actions, { type: 'notify', title: 'x' }] }),
    ).toBeNull();
    expect(parseDoorRule(doorRule({ ...base, light: 'lock.front' }, 'x'))).toBeNull();
    expect(parseDoorRule(doorRule({ ...base, hold: '13h' }, 'x'))).toBeNull();
  });

  it('finds the rules of an entity and the lights still free', () => {
    const rules = doorRules([
      record('a', doorRule(base, 'x')),
      record('b', { ...doorRule(base, 'x'), mode: 'single' }),
    ]);
    expect(rules.map((r) => r.automation.id)).toEqual(['a']);
    expect(doorRulesOf(rules, 'light.l')).toHaveLength(1);
    expect(doorRulesOf(rules, 'binary_sensor.d')).toHaveLength(1);
    expect(doorRulesOf(rules, 'light.other')).toEqual([]);
    const list = [
      { id: 'light.l', domain: 'light' },
      { id: 'switch.s', domain: 'switch' },
      { id: 'lock.k', domain: 'lock' },
    ];
    expect(freeLights(list, rules).map((e) => e.id)).toEqual(['switch.s']);
  });

  it('checks sensors and times', () => {
    expect(isDoor({ domain: 'binary_sensor', device_class: 'contact' })).toBe(true);
    expect(isDoor({ domain: 'binary_sensor', device_class: 'smoke' })).toBe(false);
    expect(['', '0m', '12h'].every(validHold)).toBe(true);
    expect(['13h', '-5m', 'soon'].some(validHold)).toBe(false);
  });
});
