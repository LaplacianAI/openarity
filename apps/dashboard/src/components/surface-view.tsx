/**
 * A surface a run showed, drawn in the dashboard's own parts: text, stacks,
 * a card, a list, a rule, a table, and the one thing it may ask, a choice or
 * a field. What the model wrote stays text; nothing in it is markup.
 *
 * Only the person a dashboard conversation is with taps a choice, and a tap
 * settles only when its message streams back: the stream, not the post, is
 * what says it was chosen.
 */
import { Check, Loader2, X } from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { absoluteTime } from "@/lib/format";
import { useMediaQuery } from "@/lib/media";
import { type Asks, labelsOf, numeric, type Part, type Surface } from "@/lib/surface";
import { cn } from "@/lib/utils";

/** A table longer than this shows its first rows and a way to see the rest. */
export const TABLE_FOLD = 10;

/** Who may answer what a surface asks, and how. */
export type Answering =
  /** The person this conversation is with, on the dashboard. */
  | {
      kind: "yours";
      /** Sends the options chosen, by position. */
      choose: (options: number[]) => void;
      /** The positions being sent, while they are. */
      sending: number[] | null;
      /** Why the last choice was not sent. */
      error: string | null;
      /** The run that showed it has ended: a choice starts it again. */
      restarts: string | null;
    }
  /** Anyone else: what they read in place of the controls. */
  | { kind: "elsewhere"; said: string };

/** How a choice was answered: whose ("You", a name), when, and where when not here (" in Telegram"). */
export type Settled = { values: string[]; by: string; at: string; where: string };

export function SurfaceView({
  surface,
  agent,
  answering,
  settled,
  fieldOpen,
}: {
  surface: Surface;
  /** The agent whose surface it is, named when it is a delegate. */
  agent: string;
  answering: Answering;
  /** The choice's answer, once it has streamed back. */
  settled: Settled | null;
  /** The field still waits: no message has been written since it was shown. */
  fieldOpen: boolean;
}) {
  const ctx: Ctx = { answering, settled, fieldOpen };
  return (
    <figure
      data-surface
      aria-label={`Shown by ${agent}`}
      className="m-0 flex max-w-[75ch] flex-col gap-2 text-sm"
    >
      {surface.root ? <PartView part={surface.root} ctx={ctx} /> : <Unreadable />}
    </figure>
  );
}

type Ctx = { answering: Answering; settled: Settled | null; fieldOpen: boolean };

function PartView({ part, ctx }: { part: Part; ctx: Ctx }): ReactNode {
  switch (part.kind) {
    case "text":
      // A model wrote it: kept as typed, with its line breaks.
      return (
        <p
          className={cn(
            "m-0 whitespace-pre-wrap break-words",
            part.caption && "text-xs text-muted-foreground",
          )}
        >
          {part.text}
        </p>
      );
    case "column":
      return (
        <div className="flex flex-col gap-2">
          {part.children.map((c, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: a stored surface never reorders
            <PartView key={i} part={c} ctx={ctx} />
          ))}
        </div>
      );
    case "row":
      return (
        <div className="flex flex-wrap items-start gap-3">
          {part.children.map((c, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: a stored surface never reorders
            <div key={i} className="min-w-0">
              <PartView part={c} ctx={ctx} />
            </div>
          ))}
        </div>
      );
    case "list":
      return (
        <ul className="m-0 list-disc space-y-1 pl-5 marker:text-muted-foreground">
          {part.children.map((c, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: a stored surface never reorders
            <li key={i}>
              <PartView part={c} ctx={ctx} />
            </li>
          ))}
        </ul>
      );
    case "card":
      return (
        <div className="rounded-lg bg-card px-4 py-3">
          {part.child ? <PartView part={part.child} ctx={ctx} /> : null}
        </div>
      );
    case "divider":
      return <hr className="my-1 border-0 border-t border-rule" />;
    case "table":
      return <Table columns={part.columns} rows={part.rows} />;
    case "choice":
      return <Choice choice={part} ctx={ctx} />;
    case "field":
      return <Field field={part} ctx={ctx} />;
    case "unknown":
      return <Unknown words={part.words} />;
  }
}

function Table({ columns, rows }: { columns: string[]; rows: string[][] }) {
  const [all, setAll] = useState(false);
  const wide = useMediaQuery("(min-width: 40rem)");
  // The button that showed the rest goes with them: focus moves to the rows.
  const body = useRef<HTMLElement>(null);
  const opened = useRef(false);
  useEffect(() => {
    if (all && opened.current) body.current?.focus();
  }, [all]);
  const shown = all ? rows : rows.slice(0, TABLE_FOLD);
  const right = columns.map((_, i) => numeric(rows, i));
  const more =
    rows.length > TABLE_FOLD && !all ? (
      <Button
        variant="ghost"
        size="sm"
        className="self-start"
        onClick={() => {
          opened.current = true;
          setAll(true);
        }}
      >
        Show all {rows.length} rows
      </Button>
    ) : null;

  if (!wide) {
    // On a phone each row is a card of its labels and values.
    return (
      <div className="flex flex-col gap-2">
        <section
          ref={body}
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
        </section>
        {more}
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-2">
      {/* Wider than the pane, it scrolls in its own box, the one place a surface
          may; focusable, so a keyboard scrolls it too. */}
      <section
        ref={body}
        aria-label={`Table of ${columns.join(", ")}`}
        // biome-ignore lint/a11y/noNoninteractiveTabindex: a box that scrolls must be reachable by keyboard
        tabIndex={0}
        className="relative overflow-x-auto rounded-lg shadow-[inset_0_0_0_1px_var(--rule)] outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        <table className="w-full border-collapse text-sm tabular-nums">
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
      </section>
      {more}
    </div>
  );
}

function Choice({ choice, ctx }: { choice: Extract<Asks, { kind: "choice" }>; ctx: Ctx }) {
  // Whether focus was in the choice, so it can follow the controls when
  // they settle into a line rather than drop to the page.
  const within = useRef(false);
  const line = useRef<HTMLParagraphElement>(null);
  const isSettled = ctx.settled !== null;
  useEffect(() => {
    if (isSettled && within.current) line.current?.focus();
  }, [isSettled]);
  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: it only notes where focus is; nothing acts on it
    <div
      onFocus={() => {
        within.current = true;
      }}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) within.current = false;
      }}
    >
      <ChoiceBody choice={choice} ctx={ctx} line={line} />
    </div>
  );
}

function ChoiceBody({
  choice,
  ctx,
  line,
}: {
  choice: Extract<Asks, { kind: "choice" }>;
  ctx: Ctx;
  line: React.RefObject<HTMLParagraphElement | null>;
}) {
  const { answering: a, settled } = ctx;
  if (settled) {
    const chosen = new Set(settled.values);
    const labels = labelsOf(choice, settled.values);
    return (
      <fieldset disabled data-choice="settled" className="m-0 flex flex-col gap-1.5 border-0 p-0">
        <Legend>{choice.label}</Legend>
        {choice.options.map((o, i) =>
          chosen.has(o.value) ? (
            <div
              // biome-ignore lint/suspicious/noArrayIndexKey: options may repeat a label
              key={i}
              className="flex min-h-10 items-center gap-2 rounded-lg bg-card px-3 font-medium shadow-[inset_0_0_0_1px_var(--sheet-edge)]"
            >
              <Check aria-hidden className="size-4 shrink-0" />
              {o.label}
            </div>
          ) : (
            <div
              // biome-ignore lint/suspicious/noArrayIndexKey: options may repeat a label
              key={i}
              className="flex min-h-10 items-center px-3 text-muted-foreground"
            >
              {o.label}
            </div>
          ),
        )}
        <p
          ref={line}
          tabIndex={-1}
          role="status"
          className="m-0 rounded text-xs text-muted-foreground outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          {settled.by} chose {labels.join(", ")}
          {settled.where} · <time dateTime={settled.at}>{absoluteTime(settled.at)}</time>
        </p>
      </fieldset>
    );
  }
  if (a.kind === "elsewhere") {
    return (
      <fieldset
        disabled
        data-choice="elsewhere"
        className="m-0 flex flex-col gap-0.5 border-0 border-l-2 border-waiting p-0 pl-3"
      >
        <Legend>{choice.label}</Legend>
        {choice.options.map((o, i) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: options may repeat a label
          <div key={i} className="flex min-h-8 items-center px-3">
            {o.label}
          </div>
        ))}
        <p className="m-0 mt-1.5 text-xs text-muted-foreground">{a.said}</p>
      </fieldset>
    );
  }
  return choice.multi ? <Several choice={choice} a={a} /> : <One choice={choice} a={a} />;
}

type Yours = Extract<Answering, { kind: "yours" }>;

/** A choice of one: a button an option, and a tap sends it. */
function One({ choice, a }: { choice: Extract<Asks, { kind: "choice" }>; a: Yours }) {
  const busy = a.sending !== null;
  return (
    <fieldset
      data-choice="open"
      className="m-0 flex flex-col gap-1.5 border-0 border-l-2 border-waiting p-0 pl-3"
    >
      <Legend>{choice.label}</Legend>
      {choice.options.map((o, i) => {
        const tapped = a.sending?.includes(i) ?? false;
        return (
          <button
            // biome-ignore lint/suspicious/noArrayIndexKey: options may repeat a label
            key={i}
            type="button"
            // Held, not disabled: the tapped one keeps its focus while it sends.
            aria-disabled={busy || undefined}
            aria-busy={tapped || undefined}
            onClick={() => {
              if (!busy) a.choose([i]);
            }}
            className={cn(
              "flex min-h-10 w-full items-center gap-2 rounded-lg border border-border-strong bg-background px-3 py-2 text-left text-foreground outline-none transition-[scale,border-color] duration-(--dur-press) ease-(--ease-out) hover:border-foreground/40 focus-visible:ring-[3px] focus-visible:ring-ring/50 active:scale-[0.97] aria-disabled:cursor-not-allowed aria-disabled:active:scale-100 max-sm:min-h-11 max-sm:text-base motion-reduce:active:scale-100",
              busy && !tapped && "opacity-60",
              tapped && "border-primary",
            )}
          >
            {tapped ? (
              <Loader2 aria-hidden className="size-3.5 shrink-0 animate-spin text-running" />
            ) : null}
            <span className="min-w-0 break-words">{o.label}</span>
            {tapped ? (
              <span className="ml-auto shrink-0 text-xs text-muted-foreground">Sending</span>
            ) : null}
          </button>
        );
      })}
      <Hint a={a} open="Tap one, or write your answer below." />
    </fieldset>
  );
}

/** A choice of several: a checkbox an option, sent together. */
function Several({ choice, a }: { choice: Extract<Asks, { kind: "choice" }>; a: Yours }) {
  const [picked, setPicked] = useState<number[]>([]);
  const busy = a.sending !== null;
  const n = picked.length;
  return (
    <fieldset
      data-choice="open"
      className="m-0 flex flex-col gap-1.5 border-0 border-l-2 border-waiting p-0 pl-3"
    >
      <Legend>{choice.label}</Legend>
      {choice.options.map((o, i) => (
        <label
          // biome-ignore lint/suspicious/noArrayIndexKey: options may repeat a label
          key={i}
          className={cn(
            "flex min-h-10 cursor-pointer items-center gap-2.5 rounded-lg border border-border-strong px-3 py-2 max-sm:min-h-11 max-sm:text-base",
            busy && "cursor-not-allowed opacity-60",
          )}
        >
          <input
            type="checkbox"
            disabled={busy}
            checked={picked.includes(i)}
            onChange={(e) =>
              setPicked((p) =>
                e.target.checked ? [...p, i].sort((x, y) => x - y) : p.filter((x) => x !== i),
              )
            }
            className="size-4 shrink-0 accent-[var(--primary)]"
          />
          <span className="min-w-0 break-words">{o.label}</span>
        </label>
      ))}
      <div className="mt-1 flex flex-wrap items-center gap-3">
        <Button
          variant="outline"
          size="sm"
          disabled={n === 0}
          // Held, not disabled, while it sends: it keeps its focus.
          aria-disabled={busy || undefined}
          aria-busy={busy || undefined}
          onClick={() => {
            if (!busy) a.choose(picked);
          }}
          className="active:scale-[0.97] max-sm:h-11 max-sm:text-base motion-reduce:active:scale-100"
        >
          {busy ? <Loader2 aria-hidden className="size-3.5 animate-spin text-running" /> : null}
          {n === 0 ? "Send choices" : n === 1 ? "Send 1 choice" : `Send ${n} choices`}
        </Button>
        <Hint a={a} open="Pick any. Or write your answer below." inline />
      </div>
    </fieldset>
  );
}

function Hint({ a, open, inline = false }: { a: Yours; open: string; inline?: boolean }) {
  if (a.error) {
    return (
      <p
        role="alert"
        className={cn("m-0 flex items-start gap-1.5 text-xs text-destructive", inline && "flex-1")}
      >
        <X aria-hidden className="mt-px size-3.5 shrink-0" />
        {a.error}
      </p>
    );
  }
  return (
    <p role="status" className={cn("m-0 text-xs text-muted-foreground", inline && "flex-1")}>
      {a.sending !== null
        ? "Sending your choice."
        : a.restarts
          ? `Choosing now starts ${a.restarts} again with your answer.`
          : open}
    </p>
  );
}

/** A field: the composer answers it, so here it is the question and where to answer. */
function Field({ field, ctx }: { field: Extract<Asks, { kind: "field" }>; ctx: Ctx }) {
  const a = ctx.answering;
  return (
    <div
      data-field={ctx.fieldOpen ? "open" : "answered"}
      className={cn("flex flex-col gap-1", ctx.fieldOpen && "border-l-2 border-waiting pl-3")}
    >
      <p className="m-0 font-medium break-words">{field.label}</p>
      {ctx.fieldOpen ? (
        <p className="m-0 text-xs text-muted-foreground">
          {a.kind === "yours" ? "Your next message answers this." : a.said}
        </p>
      ) : null}
    </div>
  );
}

function Legend({ children }: { children: ReactNode }) {
  return <legend className="mb-2 p-0 font-medium break-words">{children}</legend>;
}

/** A surface that could not be read at all: nothing a reload would change. */
function Unreadable() {
  return (
    <p
      data-part="unreadable"
      className="m-0 rounded-lg border border-dashed border-border-strong px-3 py-2 text-xs text-muted-foreground"
    >
      What was shown here could not be read, so it is not drawn.
    </p>
  );
}

/** A part this dashboard does not know yet: its words, and how to see it drawn. */
function Unknown({ words: w }: { words: string }) {
  return (
    <div
      data-part="unknown"
      className="rounded-lg border border-dashed border-border-strong px-3 py-2"
    >
      {w ? <p className="m-0 whitespace-pre-wrap break-words">{w}</p> : null}
      <p className="m-0 text-xs text-muted-foreground">
        This dashboard cannot draw part of what was shown. Reload to update.
      </p>
    </div>
  );
}
