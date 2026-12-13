/**
 * A chart a run showed: bars across, one row a category, or a line over
 * time, in the four series colours and never a status one. A legend names
 * two series or more, and Table shows every number, so nothing is told by
 * colour alone.
 */
import { useLayoutEffect, useRef, useState } from "react";

import { SurfaceTable, TABLE_FOLD } from "@/components/surface-table";
import { Button } from "@/components/ui/button";
import { domain, labelled, number, tick, ticks } from "@/lib/chart";
import type { Part } from "@/lib/surface";
import { cn } from "@/lib/utils";

type Chart = Extract<Part, { kind: "chart" }>;

/** The series colours in order: the first series the first colour, always. */
const SERIES = ["var(--series-1)", "var(--series-2)", "var(--series-3)", "var(--series-4)"];

export function SurfaceChart({ chart }: { chart: Chart }) {
  const [table, setTable] = useState(false);
  const name = chart.title || (chart.mark === "line" ? "Line chart" : "Bar chart");
  const several = chart.series.length > 1;
  return (
    // biome-ignore lint/a11y/useSemanticElements: a fieldset groups form controls; this is a chart and its view
    <div role="group" aria-label={name} className="flex flex-col gap-2.5">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-2">
        {chart.title ? <p className="m-0 font-medium">{chart.title}</p> : null}
        {several ? <Legend chart={chart} /> : null}
        <View table={table} onTable={setTable} />
      </div>
      {table ? (
        <SurfaceTable columns={columnsOf(chart)} rows={rowsOf(chart)} />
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

/** Each series' name beside its colour: a short bar for bars, a stroke for a line. */
function Legend({ chart }: { chart: Chart }) {
  return (
    <ul
      aria-label="Legend"
      className="m-0 flex list-none flex-wrap gap-x-3.5 gap-y-1 p-0 text-xs text-muted-foreground"
    >
      {chart.series.map((s, i) => (
        <li key={s.name} className="flex items-center gap-1.5">
          <span
            aria-hidden
            className={cn("block w-3", chart.mark === "line" ? "h-0.5" : "h-2 rounded-[2px]")}
            style={{ background: SERIES[i] }}
          />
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
  const [all, setAll] = useState(false);
  const [lo, hi] = domain(chart.series.map((s) => s.values));
  const span = hi - lo;
  const several = chart.series.length > 1;
  const shown = all ? chart.categories : chart.categories.slice(0, TABLE_FOLD);
  return (
    <div className="flex flex-col gap-2">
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
              {chart.series.map((s, i) => {
                const v = s.values[j] ?? null;
                const size = v === null ? 0 : (Math.abs(v) / span) * 100;
                const from = v === null ? 0 : ((Math.min(v, 0) - lo) / span) * 100;
                return (
                  <span
                    key={s.name}
                    className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2"
                  >
                    <span aria-hidden className={cn("relative block", several ? "h-2.5" : "h-4")}>
                      <span
                        className={cn(
                          "absolute inset-y-0 block",
                          v !== null && v < 0 ? "rounded-l-[4px]" : "rounded-r-[4px]",
                        )}
                        style={{ left: `${from}%`, width: `${size}%`, background: SERIES[i] }}
                      />
                    </span>
                    <span className="min-w-[4ch] text-right text-xs tabular-nums">
                      {several ? <span className="sr-only">{s.name} </span> : null}
                      {number(v)}
                    </span>
                  </span>
                );
              })}
            </span>
          </li>
        ))}
      </ul>
      {chart.categories.length > TABLE_FOLD && !all ? (
        <Button
          variant="ghost"
          size="sm"
          className="self-start max-sm:h-11"
          onClick={() => setAll(true)}
        >
          Show all {chart.categories.length}
        </Button>
      ) : null}
    </div>
  );
}

/** The plot's height and its margins, in CSS pixels; its width is the pane's. */
const HEIGHT = 220;
const TOP = 12;
const BOTTOM = 28;
const RIGHT = 12;
/** Room an axis label takes, to decide how many fit along the bottom. */
const LABEL_ROOM = 88;
/** Markers on every point while the points are few enough to tell apart. */
const MARKED = 16;

/**
 * Lines over the categories, drawn at the pane's own width so text stays its
 * size on a phone. Hovering a category draws a guide and names every
 * series' value there.
 */
function Lines({ chart, name }: { chart: Chart; name: string }) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(640);
  const [at, setAt] = useState<number | null>(null);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const measure = () => {
      // jsdom lays nothing out: keep the width it was given.
      if (el.clientWidth > 0) setWidth(el.clientWidth);
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const watch = new ResizeObserver(measure);
    watch.observe(el);
    return () => watch.disconnect();
  }, []);

  const [lo0, hi0] = domain(chart.series.map((s) => s.values));
  const marks = ticks(lo0, hi0);
  const lo = marks[0] ?? lo0;
  const hi = marks.at(-1) ?? hi0;
  const left = 8 + Math.max(...marks.map((m) => tick(m).length)) * 7;
  const plotW = Math.max(1, width - left - RIGHT);
  const plotH = HEIGHT - TOP - BOTTOM;
  const n = chart.categories.length;
  const x = (j: number) => left + (n === 1 ? plotW / 2 : (j * plotW) / (n - 1));
  const y = (v: number) => TOP + ((hi - v) / (hi - lo)) * plotH;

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

  const named = labelled(n, Math.max(1, Math.floor(plotW / LABEL_ROOM)));
  const onMove = (e: React.PointerEvent<SVGSVGElement>) => {
    const px = e.clientX - e.currentTarget.getBoundingClientRect().left;
    const j = n === 1 ? 0 : Math.round(((px - left) / plotW) * (n - 1));
    setAt(Math.min(n - 1, Math.max(0, j)));
  };

  return (
    <div ref={box} className="relative">
      <svg
        width={width}
        height={HEIGHT}
        role="img"
        aria-label={`${name}: ${chart.series.map((s) => s.name).join(", ")}, ${chart.categories[0] ?? ""} to ${chart.categories.at(-1) ?? ""}. Choose Table for every number.`}
        className="block touch-pan-y"
        onPointerMove={onMove}
        onPointerLeave={() => setAt(null)}
      >
        {marks.map((m) => (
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
              x={left - 8}
              y={y(m) + 4}
              textAnchor="end"
              fontSize={11}
              fill="var(--muted-foreground)"
            >
              {tick(m)}
            </text>
          </g>
        ))}
        {named.map((j) => (
          <text
            key={j}
            x={x(j)}
            y={HEIGHT - 8}
            fontSize={11}
            fill="var(--muted-foreground)"
            textAnchor={n > 1 && j === 0 ? "start" : n > 1 && j === n - 1 ? "end" : "middle"}
          >
            {chart.categories[j]}
          </text>
        ))}
        {chart.series.map((s, i) => (
          <g key={s.name}>
            <path
              d={path(s.values)}
              fill="none"
              stroke={SERIES[i]}
              strokeWidth={2}
              strokeLinejoin="round"
              strokeLinecap="round"
            />
            {s.values.map((v, j) =>
              v !== null && (n <= MARKED || j === n - 1 || s.values[j - 1] == null) ? (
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
              y1={TOP}
              y2={TOP + plotH}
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
      {at !== null ? <Tip chart={chart} at={at} x={x(at)} width={width} /> : null}
    </div>
  );
}

/** What hovering a category says: its name and every series' value there. */
function Tip({ chart, at, x, width }: { chart: Chart; at: number; x: number; width: number }) {
  // Beside the guide, on whichever side has room.
  const right = x > width / 2;
  return (
    <div
      role="tooltip"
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

function columnsOf(chart: Chart): string[] {
  return ["", ...chart.series.map((s) => s.name)];
}

function rowsOf(chart: Chart): string[][] {
  return chart.categories.map((c, j) => [
    c,
    ...chart.series.map((s) => number(s.values[j] ?? null)),
  ]);
}
