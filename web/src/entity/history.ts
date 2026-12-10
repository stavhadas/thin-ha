// Turns history points (FR-51) into chart data: numbers stay numbers, on/off
// becomes 1/0 for a timeline, and anything else is a gap.
export const RANGES = { '6h': 6, '24h': 24, '7d': 168 } as const;
export type Range = keyof typeof RANGES;

export interface Point {
  t: string;
  state: unknown;
}

export function value(state: unknown): number | null {
  if (typeof state === 'number') return state;
  if (state === 'on') return 1;
  if (state === 'off') return 0;
  return null;
}

/** True when the points are on/off, not measurements. */
export function isBinary(points: readonly Point[]): boolean {
  return (
    points.length > 0 &&
    points.every(
      (p) =>
        p.state === 'on' ||
        p.state === 'off' ||
        p.state === null ||
        p.state === 'unavailable' ||
        p.state === 'unknown',
    )
  );
}

/**
 * uPlot's columns: x in Unix seconds and y. The first point starts at `from`
 * if it is older, and the last value runs on to `now`.
 */
export function columns(
  points: readonly Point[],
  from: Date,
  now: Date,
): [number[], (number | null)[]] {
  const xs: number[] = [];
  const ys: (number | null)[] = [];
  const start = from.getTime() / 1000;
  for (const p of points) {
    const x = Math.max(start, Date.parse(p.t) / 1000);
    if (Number.isNaN(x)) continue;
    xs.push(x);
    ys.push(value(p.state));
  }
  if (ys.length > 0) {
    xs.push(now.getTime() / 1000);
    ys.push(ys[ys.length - 1] ?? null);
  }
  return [xs, ys];
}
