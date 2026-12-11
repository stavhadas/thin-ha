import { describe, expect, it } from 'vitest';
import type { AutomationDoc } from '../api/client';
import {
  blank,
  clean,
  joinDuration,
  needsAttention,
  rowOf,
  seconds,
  slugOf,
  splitDuration,
  usesEntity,
} from './model';

describe('durations', () => {
  it('splits into the largest whole unit', () => {
    expect(splitDuration('90m')).toEqual({ n: 90, unit: 'm' });
    expect(splitDuration('2h')).toEqual({ n: 2, unit: 'h' });
    expect(splitDuration('1h30m')).toEqual({ n: 90, unit: 'm' });
    expect(splitDuration('45s')).toEqual({ n: 45, unit: 's' });
    expect(splitDuration(undefined)).toBeNull();
    expect(splitDuration('soon')).toBeNull();
  });

  it('reads and writes signed offsets', () => {
    expect(seconds('-30m')).toBe(-1800);
    expect(joinDuration(-30, 'm', true)).toBe('-30m');
    expect(joinDuration(-30, 'm')).toBe('');
    expect(joinDuration(null, 'm')).toBe('');
    expect(joinDuration(1.5, 'h')).toBe('1h');
  });
});

describe('the document', () => {
  it('leaves out empty optional fields', () => {
    const doc: AutomationDoc = {
      version: 1,
      name: '  Hall  ',
      enabled: true,
      mode: 'single',
      triggers: [{ type: 'state', entity: 'switch.a', to: 'on', from: undefined, for: '' }],
      conditions: [],
      actions: [
        { type: 'command', entity: 'light.a', command: 'turn_on', params: {} },
        { type: 'if', conditions: [], then: [{ type: 'delay', duration: '5m' }], else: [] },
      ],
    };
    expect(clean(doc)).toEqual({
      version: 1,
      name: 'Hall',
      enabled: true,
      mode: 'single',
      triggers: [{ type: 'state', entity: 'switch.a', to: 'on' }],
      actions: [
        { type: 'command', entity: 'light.a', command: 'turn_on' },
        { type: 'if', conditions: [], then: [{ type: 'delay', duration: '5m' }] },
      ],
    });
  });

  it('gives new rows usable defaults', () => {
    expect(blank('action', 'command', 'timer.eggs')).toMatchObject({ command: 'start' });
    expect(blank('action', 'helper', 'toggle.guest')).toMatchObject({ command: 'turn_on' });
    expect(blank('condition', 'or')).toEqual({ type: 'or', conditions: [] });
  });

  it('finds the row of an error path', () => {
    expect(rowOf('/actions/1/then/0/entity')).toBe('/actions/1/then/0');
    expect(rowOf('/triggers/0/for')).toBe('/triggers/0');
    expect(rowOf('/actions/0/until/entity')).toBe('/actions/0');
    expect(rowOf('/conditions/0/conditions/1/is')).toBe('/conditions/0/conditions/1');
    expect(rowOf('/name')).toBe('');
    expect(rowOf('/actions')).toBe('');
  });

  it('finds entities at any depth (FR-24)', () => {
    const doc = { actions: [{ type: 'wait', until: { type: 'state', entity: 'switch.a' } }] };
    expect(usesEntity(doc, 'switch.a')).toBe(true);
    expect(usesEntity(doc, 'switch.b')).toBe(false);
  });

  it('flags broken or failed automations', () => {
    expect(needsAttention({ problems: [{}] })).toBe(true);
    expect(needsAttention({ problems: [], last_result: 'stopped_on_error' })).toBe(true);
    expect(needsAttention({ problems: [], last_result: 'completed' })).toBe(false);
  });

  it('makes a helper slug', () => {
    expect(slugOf('Guest mode')).toBe('guest_mode');
    expect(slugOf('  Café — 2! ')).toBe('cafe_2');
    expect(slugOf('!!!')).toBe('');
  });
});
