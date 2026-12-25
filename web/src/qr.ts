// A small QR code encoder (ISO/IEC 18004) for the remote address: byte mode,
// error correction level M, versions 1–6 (up to 106 bytes). Only the Remote
// access page needs it, so it is loaded there (decision 0017).

// Per version: all codewords, error correction codewords per block, blocks.
const VERSIONS: readonly (readonly [number, number, number])[] = [
  [26, 10, 1],
  [44, 16, 1],
  [70, 26, 1],
  [100, 18, 2],
  [134, 24, 2],
  [172, 16, 4],
];

/** Multiplies in GF(256) with the polynomial 0x11d. */
function mul(a: number, b: number): number {
  let r = 0;
  for (let i = 7; i >= 0; i--) {
    r = (r << 1) ^ ((r >> 7) * 0x11d);
    if ((b >> i) & 1) r ^= a;
  }
  return r;
}

/** The Reed–Solomon remainder of data: n error correction codewords. */
function correction(data: readonly number[], n: number): number[] {
  const gen = Array.from({ length: n }, (_, i) => Number(i === n - 1));
  let root = 1;
  for (let i = 0; i < n; i++) {
    for (let j = 0; j < n; j++) {
      gen[j] = mul(gen[j] ?? 0, root) ^ (gen[j + 1] ?? 0);
    }
    root = mul(root, 2);
  }
  const rem = Array.from({ length: n }, () => 0);
  for (const d of data) {
    const f = d ^ (rem.shift() ?? 0);
    rem.push(0);
    for (let j = 0; j < n; j++) rem[j] = (rem[j] ?? 0) ^ mul(gen[j] ?? 0, f);
  }
  return rem;
}

/** All codewords in the order they are drawn. */
function codewords(bytes: Uint8Array, all: number, ecc: number, blocks: number): number[] {
  const room = all - ecc * blocks;
  const bits: number[] = [];
  const put = (value: number, n: number) => {
    for (let i = n - 1; i >= 0; i--) bits.push((value >> i) & 1);
  };
  put(4, 4); // byte mode
  put(bytes.length, 8);
  for (const b of bytes) put(b, 8);
  put(0, Math.min(4, room * 8 - bits.length));
  while (bits.length % 8) bits.push(0);
  const data: number[] = [];
  for (let i = 0; i < bits.length; i += 8)
    data.push(bits.slice(i, i + 8).reduce((v, b) => v * 2 + b, 0));
  for (let pad = 0xec; data.length < room; pad ^= 0xec ^ 0x11) data.push(pad);

  const size = room / blocks; // equal in these versions
  const parts = Array.from({ length: blocks }, (_, i) => data.slice(i * size, (i + 1) * size));
  const checks = parts.map((p) => correction(p, ecc));
  const out: number[] = [];
  for (const [list, n] of [
    [parts, size],
    [checks, ecc],
  ] as const)
    for (let i = 0; i < n; i++) for (const p of list) out.push(p[i] ?? 0);
  return out;
}

const MASKS: readonly ((x: number, y: number) => boolean)[] = [
  (x, y) => (x + y) % 2 === 0,
  (_, y) => y % 2 === 0,
  (x) => x % 3 === 0,
  (x, y) => (x + y) % 3 === 0,
  (x, y) => (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0,
  (x, y) => ((x * y) % 2) + ((x * y) % 3) === 0,
  (x, y) => (((x * y) % 2) + ((x * y) % 3)) % 2 === 0,
  (x, y) => (((x + y) % 2) + ((x * y) % 3)) % 2 === 0,
];

/** The 15 format bits: level M and the mask, protected by a BCH code. */
function format(mask: number): number {
  let rem = mask;
  for (let i = 0; i < 10; i++) rem = (rem << 1) ^ ((rem >> 9) * 0x537);
  return ((mask << 10) | rem) ^ 0x5412;
}

/** How hard a code is to read: the standard's four penalty rules. */
function penalty(m: readonly (readonly boolean[])[]): number {
  const n = m.length;
  let score = 0;
  let dark = 0;
  const lines = [
    ...m.map((row) => row.map((c) => (c ? '1' : '0')).join('')),
    ...m.map((_, x) => m.map((row) => (row[x] ? '1' : '0')).join('')),
  ];
  for (const line of lines) {
    for (const run of line.match(/0{5,}|1{5,}/g) ?? []) score += run.length - 2;
    for (let i = 0; i + 11 <= n; i++) {
      const s = line.slice(i, i + 11);
      if (s === '10111010000' || s === '00001011101') score += 40;
    }
  }
  for (let y = 0; y < n; y++) {
    for (let x = 0; x < n; x++) {
      const c = m[y]?.[x];
      if (c) dark++;
      if (x && y && c === m[y - 1]?.[x] && c === m[y]?.[x - 1] && c === m[y - 1]?.[x - 1])
        score += 3;
    }
  }
  return score + Math.floor(Math.abs((dark * 20) / (n * n) - 10)) * 10;
}

/** Encodes text as rows of modules, true for dark, without the quiet zone. */
export function encode(text: string): boolean[][] {
  const bytes = new TextEncoder().encode(text);
  // mode and length take 12 bits, so 2 codewords at most
  const index = VERSIONS.findIndex(([all, ecc, blocks]) => bytes.length + 2 <= all - ecc * blocks);
  const version = VERSIONS[index];
  if (!version) throw new RangeError('too long for a QR code');
  const n = 21 + 4 * index;
  const m = Array.from({ length: n }, () => Array.from({ length: n }, () => false));
  const fixed = m.map((row) => row.map(() => false));
  const set = (x: number, y: number, dark: boolean) => {
    const row = m[y];
    const mark = fixed[y];
    if (!row || !mark || x < 0 || x >= n) return;
    row[x] = dark;
    mark[x] = true;
  };
  const square = (cx: number, cy: number, r: number, light: readonly number[]) => {
    for (let dy = -r; dy <= r; dy++)
      for (let dx = -r; dx <= r; dx++)
        set(cx + dx, cy + dy, !light.includes(Math.max(Math.abs(dx), Math.abs(dy))));
  };
  const drawFormat = (mask: number) => {
    const bits = format(mask);
    const bit = (i: number) => ((bits >> i) & 1) === 1;
    for (let i = 0; i < 15; i++) {
      // around the top left corner, skipping the timing pattern
      if (i < 6) set(8, i, bit(i));
      else if (i < 8) set(8, i + 1, bit(i));
      else if (i === 8) set(7, 8, bit(i));
      else set(14 - i, 8, bit(i));
      // and split between the other two
      if (i < 8) set(n - 1 - i, 8, bit(i));
      else set(8, n - 15 + i, bit(i));
    }
    set(8, n - 8, true);
  };

  for (let i = 0; i < n; i++) {
    set(6, i, i % 2 === 0);
    set(i, 6, i % 2 === 0);
  }
  square(3, 3, 4, [2, 4]);
  square(n - 4, 3, 4, [2, 4]);
  square(3, n - 4, 4, [2, 4]);
  if (index > 0) square(n - 7, n - 7, 2, [1]);
  drawFormat(0); // reserves its place

  // The data goes in columns of two, from the bottom right, up and down.
  const data = codewords(bytes, ...version);
  let i = 0;
  let up = true;
  for (let right = n - 1; right > 0; right -= 2) {
    if (right === 6) right = 5;
    for (let step = 0; step < n; step++) {
      const y = up ? n - 1 - step : step;
      for (const x of [right, right - 1]) {
        const row = m[y];
        if (!row || fixed[y]?.[x]) continue;
        row[x] = (((data[i >> 3] ?? 0) >> (7 - (i & 7))) & 1) === 1;
        i++;
      }
    }
    up = !up;
  }

  const flip = (mask: number) => {
    const masked = MASKS[mask];
    m.forEach((row, y) => {
      row.forEach((c, x) => {
        if (!fixed[y]?.[x] && masked?.(x, y)) row[x] = !c;
      });
    });
  };
  let best = 0;
  let low = Infinity;
  for (let mask = 0; mask < 8; mask++) {
    flip(mask);
    drawFormat(mask);
    const score = penalty(m);
    if (score < low) [best, low] = [mask, score];
    flip(mask); // undo
  }
  flip(best);
  drawFormat(best);
  return m;
}

/** An SVG path that draws the dark modules, one unit each. */
export function path(m: readonly (readonly boolean[])[]): string {
  return m
    .flatMap((row, y) => row.map((c, x) => (c ? `M${String(x)} ${String(y)}h1v1h-1z` : '')))
    .join('');
}
