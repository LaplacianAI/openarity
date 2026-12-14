/**
 * A chart a run showed: bars across, one row a category, or a line over
 * time, in the four series colours and never a status one. A legend names
 * two series or more, each line has its own dash as well as its colour, and
 * Table shows every number, so nothing is told by colour alone.
 */
import { type KeyboardEvent, type PointerEvent, useEffect, useRef, useState } from "react";

import { useFold } from "@/components/fold";
import { useResized } from "@/components/resized";
import { SurfaceTable } from "@/components/surface-table";
import { Button } from "@/components/ui/button";
import { domain, labelled, number, tickLabels, ticks } from "@/lib/chart";
import type { Part } from "@/lib/surface";
import { cn } from "@/lib/utils";

type Chart = Extract<Part, { kind: "chart" }>;

/** The series colours in order: the first series the first colour, always. */
const SERIES = ["var(--series-1)", "var(--series-2)", "var(--series-3)", "var(--series-4)"];
/** Each line's dash, in the same order, so two lines differ without colour. */
const DASH = [undefined, "6 3", "1.5 3", "8 3 1.5 3"];

/** The table's first column: what each row is one of. */
const CATEGORY = "Category";

export function SurfaceChart({ chart }: { chart: Chart }) {
  const [table, setTable] = useState(false);
  const name = chart.title || (chart.mark === "line" ? "Line chart" : "Bar chart");
  return (
    // biome-ignore lint/a11y/useSemanticElements: a fieldset groups form controls; this is a chart and its view
    <div role="group" aria-label={name} className="flex flex-col gap-2.5">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-2">
        {chart.title ? <p className="m-0 font-medium">{chart.title}</p> : null}
        {chart.series.length > 1 ? <Legend chart={chart} /> : null}
        <View table={table} onTable={setTable} />
      </div>
      {table ? (
        <SurfaceTable
          columns={[CATEGORY, ...chart.series.map((s) => s.name)]}
          rows={chart.categories.map((c, j) => [
            c,
            ...chart.series.map((s) => number(s.values[j] ?? null)),
          ])}
          name={`${name}, as a table`}
        />
      ) : chart.mark === "line" ? (
        <Lines chart={chart} name={name} />
      ) : (
        <Bars chart={chart} />
      )}
      {chart.unit ? <p className="m-0 text-xs text-muted-foreground">In {chart.unit}.</p> : null}
    </div>
  );
}

/** Chart or Table: one pressed at a time. */
function View({ table, onTable }: { table: boolean; onTable: (t: boolean) => void }) {
  const choice = (label: string, pressed: boolean, to: boolean) => (
    <button
      type="button"
      aria-pressed={pressed}
      onClick={() => onTable(to)}
      className={cn(
        "h-7 rounded-md px-2.5 text-xs outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 max-sm:h-11 max-sm:px-4",
        pressed
          ? "bg-background text-foreground shadow-[inset_0_0_0_1px_var(--border)]"
          : "text-muted-foreground",
      )}
    >
      {label}
    </button>
  );
  return (
    // biome-ignore lint/a11y/useSemanticElements: two toggle buttons, not a form's fieldset
    <div role="group" aria-label="View" className="ml-auto inline-flex rounded-lg bg-surface p-0.5">
      {choice("Chart", !table, false)}
      {choice("Table", table, true)}
    </div>
  );
}

/** Each series' name beside its mark: a short bar for bars, a line in its dash for a line. */
function Legend({ chart }: { chart: Chart }) {
  return (
    <ul
      aria-label="Legend"
      className="m-0 flex list-none flex-wrap gap-x-3.5 gap-y-1 p-0 text-xs text-muted-foreground"
    >
      {chart.series.map((s, i) => (
        <li key={s.name} className="flex items-center gap-1.5">
          {chart.mark === "line" ? (
            <svg aria-hidden width={16} height={6} className="block">
              <line
                x1={0}
                x2={16}
                y1={3}
                y2={3}
                stroke={SERIES[i]}
                strokeWidth={2}
                strokeDasharray={DASH[i]}
              />
            </svg>
          ) : (
            <span
              aria-hidden
              className="block h-2 w-3 rounded-[2px]"
              style={{ background: SERIES[i] }}
            />
          )}
          {s.name}
        </li>
      ))}
    </ul>
  );
}

/**
 * A row a category: its name, a bar a series from the same baseline, and
 * each value beside its bar, so a reader never has to hover for a number.
 */
function Bars({ chart }: { chart: Chart }) {
  const [lo, hi] = domain(chart.series.map((s) => s.values));
  const span = hi - lo;
  const several = chart.series.length > 1;
  const { shown, folded, open, body } = useFold(chart.categories);
  return (
    <div className="flex flex-col gap-2">
      <div
        ref={body}
        tabIndex={-1}
        className="rounded-lg outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        <ul className="m-0 flex list-none flex-col gap-1.5 border-y border-rule p-0 py-3">
          {shown.map((cat, j) => (
            <li
              // biome-ignore lint/suspicious/noArrayIndexKey: a stored surface never reorders
              key={j}
              className="grid grid-cols-[minmax(0,7.5rem)_minmax(0,1fr)] items-center gap-3 max-sm:grid-cols-1 max-sm:gap-1"
            >
              <span className="truncate" title={cat}>
                {cat}
              </span>
              <span className="flex flex-col gap-0.5">
                {chart.series.map((s, i) => (
                  <Bar
                    key={s.name}
                    v={s.values[j] ?? null}
                    lo={lo}
                    span={span}
                    color={SERIES[i]}
                    thin={several}
                    label={several ? s.name : null}
                  />
                ))}
              </span>
            </li>
          ))}
        </ul>
      </div>
      {folded ? (
        <Button variant="ghost" size="sm" className="self-start max-sm:h-11" onClick={open}>
          Show all {chart.categories.length}
        </Button>
      ) : null}
    </div>
  );
}

/** One bar from the baseline, leftward for a value below zero, and its value beside it. */
function Bar(p: {
  v: number | null;
  lo: number;
  span: number;
  color: string | undefined;
  thin: boolean;
  label: string | null;
}) {
  const size = p.v === null ? 0 : (Math.abs(p.v) / p.span) * 100;
  const from = p.v === null ? 0 : ((Math.min(p.v, 0) - p.lo) / p.span) * 100;
  return (
    <span className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2">
      <span aria-hidden className={cn("relative block", p.thin ? "h-2.5" : "h-4")}>
        <span
          className={cn(
            "absolute inset-y-0 block",
            p.v !== null && p.v < 0 ? "rounded-l-[4px]" : "rounded-r-[4px]",
          )}
          style={{ left: `${from}%`, width: `${size}%`, background: p.color }}
        />
      </span>
      <span className="min-w-[4ch] text-right text-xs tabular-nums">
        {p.label ? <span className="sr-only">{p.label} </span> : null}
        {number(p.v)}
      </span>
    </span>
  );
}

/** The plot's size and margins in CSS pixels; its width is the pane's, 640 until measured. */
const PLOT = {
  width: 640,
  height: 220,
  top: 12,
  bottom: 28,
  right: 12,
  /** Between an axis label and the plot. */
  gap: 8,
  /** An 11px label's character, wide enough for digits and capitals. */
  char: 7,
  /** Room an axis label takes, to decide how many fit along the bottom. */
  label: 88,
  /** Markers on every point while the points are few enough to tell apart. */
  marked: 16,
};

/** The most of a category an axis label shows; the rest is in its title and the table. */
const LABEL_CHARS = Math.floor(PLOT.label / PLOT.char) - 1;

function clipped(s: string): string {
  const cs = [...s];
  return cs.length <= LABEL_CHARS ? s : `${cs.slice(0, LABEL_CHARS - 1).join("")}…`;
}

/** Where a category's label is anchored: the first from its start, the last from its end. */
function anchor(j: number, n: number): "start" | "middle" | "end" {
  if (n > 1 && j === 0) return "start";
  if (n > 1 && j === n - 1) return "end";
  return "middle";
}

/**
 * Lines over the categories, drawn at the pane's own width so text stays its
 * size on a phone. Hovering a category, or moving to it with the arrow keys,
 * draws a guide and names every series' value there.
 */
function Lines({ chart, name }: { chart: Chart; name: string }) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(PLOT.width);
  const [at, setAt] = useState<number | null>(null);
  // jsdom lays nothing out: keep the width it was given.
  useResized(box, (el) => el.clientWidth > 0 && setWidth(el.clientWidth));
  // A tip shown by hover or by key goes with Escape, wherever focus is.
  useEffect(() => {
    if (at === null) return;
    const close = (e: globalThis.KeyboardEvent) => {
      if (e.key === "Escape") setAt(null);
    };
    window.addEventListener("keydown", close);
    return () => window.removeEventListener("keydown", close);
  }, [at]);

  const [lo0, hi0] = domain(chart.series.map((s) => s.values));
  const marks = ticks(lo0, hi0);
  const labels = tickLabels(marks);
  const lo = marks[0] ?? lo0;
  const hi = marks.at(-1) ?? hi0;
  const left = PLOT.gap * 2 + Math.max(...labels.map((l) => l.length)) * PLOT.char;
  const plotW = Math.max(1, width - left - PLOT.right);
  const plotH = PLOT.height - PLOT.top - PLOT.bottom;
  const n = chart.categories.length;
  const x = (j: number) => left + (n === 1 ? plotW / 2 : (j * plotW) / (n - 1));
  const y = (v: number) => PLOT.top + ((hi - v) / (hi - lo)) * plotH;

  const path = (vs: (number | null)[]) => {
    let d = "";
    let pen = false;
    vs.forEach((v, j) => {
      if (v === null) {
        pen = false;
        return;
      }
      d += `${pen ? "L" : "M"}${x(j).toFixed(1)},${y(v).toFixed(1)} `;
      pen = true;
    });
    return d.trim();
  };

  const named = labelled(n, Math.max(1, Math.floor(plotW / PLOT.label)));
  const onMove = (e: PointerEvent<SVGSVGElement>) => {
    const px = e.clientX - e.currentTarget.getBoundingClientRect().left;
    const j = n === 1 ? 0 : Math.round(((px - left) / plotW) * (n - 1));
    setAt(Math.min(n - 1, Math.max(0, j)));
  };
  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const to: Record<string, number> = {
      ArrowLeft: (at ?? n) - 1,
      ArrowRight: (at ?? -1) + 1,
      Home: 0,
      End: n - 1,
    };
    const j = to[e.key];
    if (j === undefined) return;
    e.preventDefault();
    setAt(Math.min(n - 1, Math.max(0, j)));
  };

  return (
    <div ref={box} className="relative">
      {/* A slider over the categories: a screen reader passes it the arrow
          keys in browse mode, and reads each point as its value. */}
      <div
        role="slider"
        tabIndex={0}
        aria-label={`${name}: ${chart.series.map((s) => s.name).join(", ")}, ${chart.categories[0] ?? ""} to ${chart.categories.at(-1) ?? ""}. Table shows every number.`}
        aria-roledescription="chart"
        aria-orientation="horizontal"
        aria-valuemin={0}
        aria-valuemax={Math.max(0, n - 1)}
        aria-valuenow={at ?? 0}
        aria-valuetext={at === null ? "Arrow keys read each point" : pointText(chart, at)}
        className="w-fit rounded-lg outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
        onKeyDown={onKey}
        onBlur={() => setAt(null)}
      >
        <svg
          aria-hidden
          width={width}
          height={PLOT.height}
          className="block touch-pan-y"
          onPointerMove={onMove}
          onPointerLeave={() => setAt(null)}
        >
          {marks.map((m, k) => (
            <g key={m}>
              <line
                x1={left}
                x2={left + plotW}
                y1={y(m)}
                y2={y(m)}
                stroke="var(--rule)"
                strokeWidth={1}
              />
              <text
                x={left - PLOT.gap}
                y={y(m) + 4}
                textAnchor="end"
                fontSize={11}
                fill="var(--muted-foreground)"
              >
                {labels[k]}
              </text>
            </g>
          ))}
          {named.map((j) => {
            const cat = chart.categories[j] ?? "";
            return (
              <text
                key={j}
                x={x(j)}
                y={PLOT.height - 8}
                fontSize={11}
                fill="var(--muted-foreground)"
                textAnchor={anchor(j, n)}
              >
                {cat === clipped(cat) ? null : <title>{cat}</title>}
                {clipped(cat)}
              </text>
            );
          })}
          {chart.series.map((s, i) => (
            <g key={s.name}>
              <path
                d={path(s.values)}
                fill="none"
                stroke={SERIES[i]}
                strokeWidth={2}
                strokeDasharray={DASH[i]}
                strokeLinejoin="round"
                strokeLinecap="round"
              />
              {s.values.map((v, j) =>
                v !== null && (n <= PLOT.marked || j === n - 1 || s.values[j - 1] == null) ? (
                  <circle
                    // biome-ignore lint/suspicious/noArrayIndexKey: a stored surface never reorders
                    key={j}
                    cx={x(j)}
                    cy={y(v)}
                    r={4}
                    fill={SERIES[i]}
                    stroke="var(--background)"
                    strokeWidth={2}
                  />
                ) : null,
              )}
            </g>
          ))}
          {at !== null ? (
            <g data-guide>
              <line
                x1={x(at)}
                x2={x(at)}
                y1={PLOT.top}
                y2={PLOT.top + plotH}
                stroke="var(--muted-foreground)"
                strokeWidth={1}
                strokeDasharray="2 3"
              />
              {chart.series.map((s, i) => {
                const v = s.values[at] ?? null;
                return v === null ? null : (
                  <circle
                    key={s.name}
                    cx={x(at)}
                    cy={y(v)}
                    r={4}
                    fill={SERIES[i]}
                    stroke="var(--background)"
                    strokeWidth={2}
                  />
                );
              })}
            </g>
          ) : null}
        </svg>
      </div>
      {at !== null ? <Tip chart={chart} at={at} x={x(at)} width={width} /> : null}
    </div>
  );
}

/** A category's values in words: "3 Dec: Researcher 61,000, Triage 25,000". */
function pointText(chart: Chart, at: number): string {
  const vs = chart.series.map((s) => `${s.name} ${number(s.values[at] ?? null) || "none"}`);
  return `${chart.categories[at] ?? ""}: ${vs.join(", ")}`;
}

/** What a hovered category shows: its name and every series' value there. */
function Tip({ chart, at, x, width }: { chart: Chart; at: number; x: number; width: number }) {
  // Beside the guide, on whichever side has room.
  const right = x > width / 2;
  return (
    <div
      aria-hidden
      data-tip
      className="pointer-events-none absolute top-2 rounded-lg bg-foreground px-2.5 py-2 text-xs text-background"
      style={right ? { right: width - x + 10 } : { left: x + 10 }}
    >
      <div className="font-medium">{chart.categories[at]}</div>
      {chart.series.map((s, i) => (
        <div key={s.name} className="flex items-center gap-2">
          <span
            aria-hidden
            className="block size-2 rounded-full"
            style={{ background: SERIES[i] }}
          />
          {s.name}
          <span className="ml-auto pl-4 tabular-nums">{number(s.values[at] ?? null)}</span>
        </div>
      ))}
    </div>
  );
}
