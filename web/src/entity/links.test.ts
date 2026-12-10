import { describe, expect, it } from 'vitest';
import type { Link } from '../api/client';
import {
  byRoom,
  linkOf,
  newLink,
  pressesOf,
  pressWord,
  withButton,
  withEntity,
  withoutButton,
  withoutEntity,
} from './links';

const link = (id: string, entities: string[], buttons: Link['document']['buttons'] = []): Link => ({
  id,
  document: { version: 1, name: id, entities, buttons },
  paused: false,
  created_at: '2027-01-01T00:00:00.000Z',
  updated_at: '2027-01-01T00:00:00.000Z',
});

const press = { entity: 'event.b', event_type: '1_single' };

describe('links', () => {
  const links = [link('l1', ['switch.a', 'switch.b']), link('l2', ['light.c'], [press])];

  it('finds the link of a device and the presses of a button', () => {
    expect(linkOf(links, 'switch.b')?.id).toBe('l1');
    expect(linkOf(links, 'event.b')).toBeUndefined();
    expect(pressesOf(links, 'event.b')).toEqual([{ link: links[1], eventType: '1_single' }]);
  });

  it('adds and removes members', () => {
    const d = newLink('A + B', ['switch.a', 'switch.b']);
    expect(withEntity(d, 'switch.a')).toBe(d);
    expect(withEntity(d, 'light.c').entities).toEqual(['switch.a', 'switch.b', 'light.c']);
    expect(withButton(withButton(d, press), press).buttons).toEqual([press]);
    expect(withoutEntity(d, 'switch.a')).toBeNull(); // one device left
    const lamp = newLink('x', ['light.c'], [press]);
    expect(withoutButton(lamp, press)).toBeNull();
    expect(withoutEntity(withButton(d, press), 'switch.a')?.entities).toEqual(['switch.b']);
    expect(withoutEntity(lamp, 'light.c')).toBeNull(); // only a button left
    expect(newLink('n'.repeat(150), ['a', 'b']).name).toHaveLength(100);
  });

  it('names presses', () => {
    expect(pressWord('1_single')).toBe('Button 1 · Single press');
    expect(pressWord('4_hold')).toBe('Button 4 · Long press');
    expect(pressWord('double')).toBe('Double press');
  });

  it('groups by room in room order', () => {
    const groups = byRoom(
      [
        { name: 'Zed', area_id: 'k' },
        { name: 'Amp', area_id: 'k' },
        { name: 'Bed', area_id: 'b' },
        { name: 'Loose', area_id: null },
        { name: 'Gone', area_id: 'deleted' },
      ],
      [
        { id: 'b', name: 'Bedroom' },
        { id: 'k', name: 'Kitchen' },
      ],
      'No room',
    );
    expect(groups.map((g) => [g.room, g.items.map((i) => i.name)])).toEqual([
      ['Bedroom', ['Bed']],
      ['Kitchen', ['Amp', 'Zed']],
      ['No room', ['Gone', 'Loose']],
    ]);
  });
});
