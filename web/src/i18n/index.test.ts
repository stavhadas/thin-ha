import { describe, expect, it } from 'vitest';
import { t, translate } from './index';

const cat = { a: { b: 'Hello {name}, {name}!', c: 'plain' }, top: 'Top' };

describe('translate', () => {
  it('finds nested and top-level keys', () => {
    expect(translate(cat, 'a.c')).toBe('plain');
    expect(translate(cat, 'top')).toBe('Top');
  });

  it('fills every placeholder', () => {
    expect(translate(cat, 'a.b', { name: 'Ana' })).toBe('Hello Ana, Ana!');
  });

  it('leaves unknown placeholders alone', () => {
    expect(translate(cat, 'a.b')).toBe('Hello {name}, {name}!');
  });

  it('returns the key when it is missing or not a leaf', () => {
    expect(translate(cat, 'a.x')).toBe('a.x');
    expect(translate(cat, 'a')).toBe('a');
    expect(translate(cat, 'top.deeper')).toBe('top.deeper');
  });
});

describe('t', () => {
  it('uses the English catalogue', () => {
    expect(t('app.name')).toBe('thin-HA');
    expect(t('app.version', { version: '1.2.3' })).toBe('Version 1.2.3');
  });
});
