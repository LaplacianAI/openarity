/**
 * A table a run showed: on a phone a card a row, wider a table that scrolls
 * in its own box when it is wider than the pane. Either way the first rows,
 * and a way to see the rest.
 */
import { type RefObject, useEffect, useLayoutEffect, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { useMediaQuery } from "@/lib/media";
import { numeric } from "@/lib/surface";
import { cn } from "@/lib/utils";

/** A table longer than this shows its first rows and a way to see the rest. */
export const TABLE_FOLD = 10;

export function SurfaceTable({ columns, rows }: { columns: string[]; rows: string[][] }) {
  const [all, setAll] = useState(false);
  const wide = useMediaQuery("(min-width: 40rem)");
  // The button that showed the rest goes with them: focus moves to the rows.
  const body = useRef<HTMLDivElement>(null);
  const opened = useRef(false);
  useEffect(() => {
    if (all && opened.current) body.current?.focus();
  }, [all]);
  const shown = all ? rows : rows.slice(0, TABLE_FOLD);
  const name = `Table of ${columns.join(", ")}`;
  return (
    <div className="flex flex-col gap-2">
      {wide ? (
        <TableRows columns={columns} rows={rows} shown={shown} name={name} body={body} />
      ) : (
        <TableCards columns={columns} shown={shown} name={name} body={body} />
      )}
      {rows.length > TABLE_FOLD && !all ? (
        <Button
          variant="ghost"
          size="sm"
          className="self-start max-sm:h-11"
          onClick={() => {
            opened.current = true;
            setAll(true);
          }}
        >
          Show all {rows.length} rows
        </Button>
      ) : null}
    </div>
  );
}

type Body = RefObject<HTMLDivElement | null>;

/** On a phone each row is a card of its labels and values. */
function TableCards({
  columns,
  shown,
  name,
  body,
}: {
  columns: string[];
  shown: string[][];
  name: string;
  body: Body;
}) {
  return (
    // A group, not a landmark: a conversation may hold many tables.
    // biome-ignore lint/a11y/useSemanticElements: a fieldset groups controls, and these are rows
    <div
      ref={body}
      role="group"
      aria-label={name}
      tabIndex={-1}
      className="rounded-lg outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
    >
      <ul className="m-0 flex list-none flex-col gap-2 p-0">
        {shown.map((r, i) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: a stored surface never reorders
          <li key={i} className="rounded-lg bg-card px-4 py-3">
            <dl className="m-0 grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)] gap-x-3 gap-y-1">
              {columns.map((col, j) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: columns may repeat a name
                <div key={j} className="contents">
                  <dt className="text-xs text-muted-foreground">{col}</dt>
                  <dd className="m-0 break-words tabular-nums">{r[j] ?? ""}</dd>
                </div>
              ))}
            </dl>
          </li>
        ))}
      </ul>
    </div>
  );
}

function TableRows({
  columns,
  rows,
  shown,
  name,
  body,
}: {
  columns: string[];
  rows: string[][];
  shown: string[][];
  name: string;
  body: Body;
}) {
  const right = columns.map((_, i) => numeric(rows, i));
  // Wider than the pane, it scrolls in its own box, the one place a surface
  // may, and only then is the box a stop for the keyboard to scroll it.
  // Measured again when the box or the table in it changes size, and when
  // "Show all" adds rows, which may be wider than those shown.
  const [scrolls, setScrolls] = useState(false);
  // biome-ignore lint/correctness/useExhaustiveDependencies: the rows shown are read through the box's width, not by name
  useLayoutEffect(() => {
    const box = body.current;
    if (!box) return;
    const measure = () => setScrolls(box.scrollWidth > box.clientWidth);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const watch = new ResizeObserver(measure);
    watch.observe(box);
    if (box.firstElementChild) watch.observe(box.firstElementChild);
    return () => watch.disconnect();
  }, [body, shown.length]);
  return (
    // A group, not a landmark: a conversation may hold many tables. Named by
    // the table's caption alone, so the name is read once.
    // biome-ignore lint/a11y/useSemanticElements: a fieldset groups controls, and this scrolls a table
    <div
      ref={body}
      role="group"
      // A box that scrolls must be reachable by keyboard.
      tabIndex={scrolls ? 0 : -1}
      className="relative overflow-x-auto rounded-lg shadow-[inset_0_0_0_1px_var(--rule)] outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
    >
      <table className="w-full border-collapse text-sm tabular-nums">
        <caption className="sr-only">{name}</caption>
        <thead>
          <tr className="text-left text-xs text-muted-foreground">
            {columns.map((col, j) => (
              <th
                // biome-ignore lint/suspicious/noArrayIndexKey: columns may repeat a name
                key={j}
                scope="col"
                className={cn(
                  "border-b border-rule px-3 py-2 font-normal",
                  right[j] && "text-right",
                )}
              >
                {col}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {shown.map((r, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: a stored surface never reorders
            <tr key={i} className="border-b border-rule last:border-b-0">
              {columns.map((_, j) => (
                <td
                  // biome-ignore lint/suspicious/noArrayIndexKey: cells have no identity of their own
                  key={j}
                  className={cn("px-3 py-2.5 align-top break-words", right[j] && "text-right")}
                >
                  {r[j] ?? ""}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
