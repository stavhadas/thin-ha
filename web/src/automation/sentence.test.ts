import { describe, expect, it } from 'vitest';
import type { Entity } from '../home/model.svelte';
import {
  actionText,
  conditionText,
  daysText,
  durationText,
  summary,
  triggerText,
  type Names,
} from './sentence';
import { depthOf, failed, nodeAt, resultText, stepText } from './trace';

const entity = (id: string, name: string, attributes: Record<string, unknown> = {}): Entity =>
  ({ id, name, domain: id.split('.')[0], attributes }) as unknown as Entity;

const all = [
  entity('light.hall', 'Hallway ceiling'),
  entity('binary_sensor.motion', 'Hallway motion', { device_class: 'motion' }),
  entity('sensor.temp', 'Living room', { unit: '°C' }),
  entity('event.btn', 'Entrance button'),
];
const names: Names = {
  entity: (id) => all.find((e) => e.id === id),
  scene: (id) => (id === 'scn_1' ? 'Evening' : undefined),
};

describe('sentences', () => {
  it('describes triggers', () => {
    expect(
      triggerText(names, { type: 'state', entity: 'binary_sensor.motion', to: 'on', for: '2m' }),
    ).toBe('Hallway motion becomes detected for 2 min');
    expect(triggerText(names, { type: 'event', entity: 'event.btn', event_type: '1_single' })).toBe(
      'Entrance button: button 1 · single press',
    );
    expect(triggerText(names, { type: 'time', at: '07:30', weekdays: ['sat', 'sun'] })).toBe(
      'At 07:30, weekends',
    );
    expect(triggerText(names, { type: 'sun', event: 'sunset', offset: '-30m' })).toBe(
      '30 min before sunset',
    );
    expect(triggerText(names, { type: 'numeric', entity: 'sensor.temp', below: 18.5 })).toBe(
      'Living room goes below 18.5 °C',
    );
  });

  it('describes conditions', () => {
    expect(conditionText(names, { type: 'time', after: '22:00', before: '06:00' })).toBe(
      'Between 22:00 and 06:00',
    );
    expect(conditionText(names, { type: 'sun', after: 'sunset', before: 'sunrise' })).toBe(
      'Between sunset and sunrise',
    );
    expect(conditionText(names, { type: 'or', conditions: [] })).toBe('Any of these (0)');
  });

  it('describes actions and names what is missing', () => {
    expect(
      actionText(names, {
        type: 'command',
        entity: 'light.hall',
        command: 'turn_on',
        params: { brightness_pct: 40 },
      }),
    ).toBe('Turn on Hallway ceiling at 40%');
    expect(actionText(names, { type: 'scene', scene: 'scn_1' })).toBe('Apply Evening');
    expect(actionText(names, { type: 'delay', duration: '1h30m' })).toBe('Wait 1 h 30 min');
    expect(actionText(names, { type: 'command', command: 'turn_off' })).toBe(
      'Turn off (choose a device)',
    );
  });

  it('summarises an automation', () => {
    const doc = {
      version: 1 as const,
      name: 'x',
      enabled: true,
      mode: 'single' as const,
      triggers: [{ type: 'time', at: '07:00' }],
      actions: [
        { type: 'scene', scene: 'scn_1' },
        { type: 'delay', duration: '5s' },
      ],
    };
    expect(summary(names, doc)).toBe('At 07:00 → Apply Evening (+1)');
  });

  it('formats days and durations', () => {
    expect(daysText([])).toBe('every day');
    expect(daysText(['mon', 'tue', 'wed', 'thu', 'fri'])).toBe('weekdays');
    expect(daysText(['wed', 'mon'])).toBe('Mon, Wed');
    expect(durationText('0s')).toBe('0 s');
  });
});

describe('trace words', () => {
  it('names results and steps', () => {
    expect(resultText('conditions_failed')).toBe('Conditions not met');
    expect(resultText('something_new')).toBe('something_new');
    expect(stepText('then', 'if')).toContain('Then');
    expect(stepText('entity_unavailable', 'command')).toBe('The device is unavailable.');
    expect(failed('stopped_on_error')).toBe(true);
    expect(failed('completed')).toBe(false);
  });

  it('finds the node of a step path', () => {
    const doc = {
      version: 1 as const,
      name: 'x',
      enabled: true,
      mode: 'single' as const,
      triggers: [],
      actions: [{ type: 'if', conditions: [], then: [{ type: 'delay', duration: '1s' }] }],
    };
    expect(nodeAt(doc, 'actions/0/then/0')?.type).toBe('delay');
    expect(nodeAt(doc, 'actions/9')).toBeUndefined();
    expect(depthOf('actions/0/then/0')).toBe(1);
    expect(depthOf('actions/0')).toBe(0);
  });
});
