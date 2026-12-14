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
  // A range a float cannot step through (the brain takes values of 1e15 at
  // most, so only a stored value past that) is drawn between its ends.
  if (
    !(step > 0) ||
    !Number.isFinite(step) ||
    !Number.isFinite(lo / step) ||
    !Number.isFinite(hi / step)
  ) {
    return [lo, hi];
  }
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

/**
 * Every number a chart writes: en-US, and a minus only on a value that is
 * still below zero once rounded, so -0 and -0.001 at two decimals read "0".
 */
function format(options: Intl.NumberFormatOptions): Intl.NumberFormat {
  return new Intl.NumberFormat("en-US", { ...options, signDisplay: "negative" });
}

const exact = format({ maximumFractionDigits: 2 });
/** Where three decimals are not enough for an axis: 0.0000001. */
const precise = format({ maximumSignificantDigits: 6 });
/** Compact formats by how many decimals they keep: 25K, then 2.5K, then 2.45K. */
const compact = [0, 1, 2, 3].map((digits) =>
  format({ notation: "compact", maximumFractionDigits: digits }),
);

/** A value as it is read beside a bar or in a table: grouped, two decimals at most. */
export function number(v: number | null): string {
  return v === null ? "" : exact.format(v);
}

/**
 * An axis's ticks as labels: short (25K, 1.5M) with the fewest decimals
 * that round none of them, so 1.5M never reads 2M and a fine step never
 * prints "0" twice. Six significant digits where three decimals are not
 * enough.
 */
export function tickLabels(marks: number[]): string[] {
  const at = (f: Intl.NumberFormat) => marks.map((m) => f.format(m));
  const whole = at(compact.at(-1) as Intl.NumberFormat);
  for (const f of compact) {
    const out = at(f);
    if (out.every((x, i) => x === whole[i]) && new Set(out).size === out.length) return out;
  }
  return at(precise);
}
