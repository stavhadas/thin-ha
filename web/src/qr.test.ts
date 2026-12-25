import { describe, expect, it } from 'vitest';
import { encode, path } from './qr';

const text = (m: boolean[][]) => m.map((r) => r.map((c) => (c ? '#' : '.')).join(''));

describe('encode', () => {
  it('picks the smallest version that fits', () => {
    // level M, byte mode: 14, 26, 42, 62, 84 and 106 bytes (ISO/IEC 18004, table 7)
    const limits = [14, 26, 42, 62, 84, 106];
    limits.forEach((n, i) => {
      expect(encode('a'.repeat(n))).toHaveLength(21 + 4 * i);
      if (i < 5) expect(encode('a'.repeat(n + 1))).toHaveLength(25 + 4 * i);
    });
    expect(() => encode('a'.repeat(107))).toThrow(RangeError);
    expect(encode('ש'.repeat(7))).toHaveLength(21); // bytes count, not letters
  });

  it('draws the patterns that readers look for', () => {
    const m = text(encode('https://home.example.ts.net'));
    const finder = ['#######', '#.....#', '#.###.#', '#.###.#', '#.###.#', '#.....#', '#######'];
    expect(m.slice(0, 7).map((r) => r.slice(0, 7))).toEqual(finder);
    expect(m.slice(0, 7).map((r) => r.slice(-7))).toEqual(finder);
    expect(m.slice(-7).map((r) => r.slice(0, 7))).toEqual(finder);
    expect(m[6]?.slice(6, -6)).toMatch(/^(#\.)+#$/);
  });
});

it('draws one square per dark module', () => {
  expect(
    path([
      [true, false],
      [false, true],
    ]),
  ).toBe('M0 0h1v1h-1zM1 1h1v1h-1z');
});
