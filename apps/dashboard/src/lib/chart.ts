/**
 * The arithmetic a chart is drawn with, apart from how it is drawn: its
 * value range, the ticks on its axis, which categories are labelled, and
 * its numbers in words. Pure.
 */

/** A series' value for each category; null where the stored value is not a number. */
export type Values = (number | null)[];

/**
 * The range one axis covers: every value, and zero, so a bar's length and a
 * line's height are read from the same baseline. Never empty.
 */
export function domain(series: Values[]): [number, number] {
  let lo = 0;
  let hi = 0;
  for (const vs of series) {
    for (const v of vs) {
      if (v === null) continue;
      lo = Math.min(lo, v);
      hi = Math.max(hi, v);
    }
  }
  return lo === hi ? [lo, lo + 1] : [lo, hi];
}

/**
 * About `count` evenly spaced round values covering [lo, hi] (steps of 1, 2
 * or 5 times a power of ten), the first at or below lo and the last at or
 * above hi.
 */
export function ticks(lo: number, hi: number, count = 4): number[] {
  const raw = (hi - lo) / count;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const norm = raw / mag;
  const step = (norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 5 ? 5 : 10) * mag;
  const first = Math.floor(lo / step);
  const last = Math.ceil(hi / step);
  const out: number[] = [];
  // Multiplied, not summed, so 0.1 + 0.2 never shows as 0.30000000000000004.
  for (let i = first; i <= last; i++) out.push(round(i * step));
  return out;
}

function round(v: number): number {
  return Number.parseFloat(v.toPrecision(12));
}

/**
 * Which of n categories to label along an axis with room for `room` labels:
 * the first and the last always, and evenly between, none crowding the last.
 */
export function labelled(n: number, room: number): number[] {
  if (n <= 0) return [];
  if (n <= room) return Array.from({ length: n }, (_, i) => i);
  const step = Math.ceil((n - 1) / Math.max(1, room - 1));
  const out: number[] = [];
  for (let i = 0; i < n - 1; i += step) out.push(i);
  // The last is always named: drop the one before it when they would touch.
  if (out.length > 1 && n - 1 - (out.at(-1) ?? 0) <= step / 2) out.pop();
  out.push(n - 1);
  return out;
}

const exact = new Intl.NumberFormat("en-US", { maximumFractionDigits: 2 });
const short = new Intl.NumberFormat("en-US", { notation: "compact", maximumFractionDigits: 1 });

/** A value as it is read beside a bar or in a table: grouped, two decimals at most. */
export function number(v: number | null): string {
  return v === null ? "" : exact.format(v);
}

/** A value on an axis: 25K, 1.5M. */
export function tick(v: number): string {
  return short.format(v);
}
