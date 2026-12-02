/**
 * A code-mode script, as one call: how it ended, the script itself, the calls
 * it made under it, what it logged, and what it returned or why it failed.
 *
 * Everything in it but the status is the script's, so the model shaped it:
 * long lines wrap anywhere rather than push the page sideways, and the
 * script's HTML is set only from shiki's output, which escapes it.
 */
import { ChevronRight, Clock, Loader2 } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";

import { StatusPill } from "@/components/status";
import { type CellResult, type CellStatus, cellSource, readCell } from "@/lib/cell";
import { duration } from "@/lib/format";
import { highlight } from "@/lib/highlight";
import type { ToolCall } from "@/lib/run-trace";

const ENDED: Record<CellStatus, string> = {
  ok: "ran",
  error: "failed",
  timeout: "ran out of time",
  limit: "hit a limit",
};

/** Past this many lines, a script's logs fold until the reader asks for all of them. */
export const LOG_FOLD = 40;

function plural(n: number, what: string): string {
  return `${n} ${what}${n === 1 ? "" : "s"}`;
}

/** The call in a script that is waiting on a person, if one is. */
function waitingOn(call: ToolCall): ToolCall | undefined {
  return call.children.find((c) => c.asked && c.asked.decision === null);
}

export function ScriptCard({
  call,
  live,
  focus,
  renderCall,
  renderResult,
}: {
  call: ToolCall;
  live: boolean;
  /** The call the reader was sent to: the card opens when it is this one or one of its calls. */
  focus: string | null;
  /** One of the script's calls, as the run view draws a call. */
  renderCall: (call: ToolCall, index: number) => ReactNode;
  /** A result that is not a script's: cut, or from a brain this dashboard does not know. */
  renderResult: (output: string) => ReactNode;
}) {
  const result = call.result;
  const cell = result && !result.error ? readCell(result.output) : null;
  const asking = waitingOn(call);
  const source = cellSource(call.arguments);
  const status = asking
    ? "waiting"
    : result === null
      ? live
        ? "running"
        : "no result"
      : result.error
        ? "refused"
        : cell
          ? ENDED[cell.status]
          : "ran";
  const calls = cell?.calls ?? call.children.filter((c) => !c.afterApproval).length;
  const focused =
    focus !== null && (focus === call.id || call.children.some((c) => c.id === focus));
  const open =
    focused ||
    asking !== undefined ||
    result === null ||
    Boolean(result.error) ||
    (cell !== null && cell.status !== "ok");

  return (
    <li
      data-call={call.name}
      data-call-id={call.id ?? undefined}
      data-state={status}
      className="first:rounded-t-lg last:rounded-b-lg"
    >
      <details open={open} className="group/card">
        <summary className="flex cursor-pointer list-none items-center gap-2 rounded-lg px-3 py-2 hover:bg-sheet/50 focus-visible:outline-2 focus-visible:outline-offset-[-2px] [&::-webkit-details-marker]:hidden">
          <ChevronRight
            aria-hidden
            className="size-3.5 shrink-0 text-muted-foreground transition-transform group-open/card:rotate-90"
          />
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
            <span className="text-sm font-medium">Script</span>
            {status === "running" ? (
              <span className="inline-flex items-center gap-1 text-xs" role="status">
                <Loader2 aria-hidden className="size-3.5 animate-spin text-running" />
                running
              </span>
            ) : (
              <StatusPill status={status} />
            )}
            <span data-calls className="text-xs text-muted-foreground tabular-nums">
              {plural(calls, "call")}
              {result === null && live ? " so far" : ""}
            </span>
            {call.truncated ? <span className="text-xs text-muted-foreground">(cut)</span> : null}
          </div>
          {result && result.durationMs !== null ? (
            <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
              {duration(result.durationMs)}
            </span>
          ) : null}
        </summary>
        <div className="space-y-3 pr-3 pb-3 pl-8.5">
          {asking?.asked ? (
            <p
              data-waiting
              className="flex items-start gap-1.5 text-xs text-foreground"
              role="status"
            >
              <Clock aria-hidden className="mt-px size-3.5 shrink-0 text-waiting" />
              <span className="min-w-0 break-words">
                Waiting for a person to approve{" "}
                <span className="font-mono">{asking.asked.request.tool || asking.name}</span>
                {asking.asked.request.code ? (
                  <>
                    {" "}
                    (code <span className="font-mono">{asking.asked.request.code}</span>)
                  </>
                ) : null}
              </span>
            </p>
          ) : null}
          {source ? <ScriptSource source={source} /> : null}
          {call.children.length > 0 ? (
            <ul
              aria-label="The script's calls"
              className="divide-y divide-rule rounded-lg shadow-[inset_0_0_0_1px_var(--color-rule)]"
            >
              {call.children.map((c, i) => renderCall(c, i))}
            </ul>
          ) : result !== null ? (
            <p className="text-xs text-muted-foreground">It called no tools.</p>
          ) : null}
          {result?.error ? (
            <p className="whitespace-pre-wrap break-words font-mono text-xs text-destructive">
              {result.error}
            </p>
          ) : cell ? (
            <CellOutcome cell={cell} />
          ) : result ? (
            renderResult(result.output)
          ) : null}
          {result?.truncated ? (
            <p className="text-xs text-muted-foreground">
              The brain cut this output at its size limit.
            </p>
          ) : null}
        </div>
      </details>
    </li>
  );
}

function Label({ children }: { children: ReactNode }) {
  return <p className="mb-1 text-xs font-medium text-muted-foreground">{children}</p>;
}

const BLOCK =
  "relative max-h-96 overflow-y-auto rounded-md bg-sheet p-2.5 font-mono text-xs leading-relaxed whitespace-pre-wrap [overflow-wrap:anywhere] shadow-[inset_0_0_0_1px_var(--color-rule)]";

function CellOutcome({ cell }: { cell: CellResult }) {
  return (
    <>
      {cell.logs ? <Logs logs={cell.logs} /> : null}
      {cell.error ? (
        <div data-cell-error>
          <Label>Error</Label>
          <p className="font-mono text-xs [overflow-wrap:anywhere] text-destructive">
            {[cell.error.name, cell.error.message].filter(Boolean).join(": ")}
          </p>
          {cell.error.frame ? (
            <p className="mt-0.5 font-mono text-xs [overflow-wrap:anywhere] text-muted-foreground">
              at {cell.error.frame}
            </p>
          ) : null}
        </div>
      ) : null}
      {cell.value !== null ? (
        <div data-cell-value>
          <Label>{cell.clipped ? "Returned (cut)" : "Returned"}</Label>
          <pre className={BLOCK}>{cell.value}</pre>
        </div>
      ) : null}
      {cell.filesDropped > 0 ? (
        <p className="text-xs text-muted-foreground">
          {plural(cell.filesDropped, "file")} the script wrote{" "}
          {cell.filesDropped === 1 ? "was" : "were"} not kept.
        </p>
      ) : null}
    </>
  );
}

function Logs({ logs }: { logs: string }) {
  const lines = logs.replace(/\n+$/, "").split("\n");
  const long = lines.length > LOG_FOLD;
  const [all, setAll] = useState(false);
  return (
    <div data-cell-logs>
      <Label>Logged</Label>
      <pre className={BLOCK}>
        {long && !all ? lines.slice(0, LOG_FOLD).join("\n") : lines.join("\n")}
      </pre>
      {long ? (
        <button
          type="button"
          aria-expanded={all}
          onClick={() => setAll(!all)}
          className="mt-1 rounded text-xs text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
        >
          {all ? "Show the first 40 lines" : `Show all ${lines.length} lines`}
        </button>
      ) : null}
    </div>
  );
}

/**
 * The script, folded until opened. Opening it loads shiki once; until it has
 * coloured the script, or if it cannot, the script shows plain in the same
 * lines, so nothing waits on it.
 */
function ScriptSource({ source }: { source: string }) {
  const [open, setOpen] = useState(false);
  const [html, setHtml] = useState<string | null>(null);
  useEffect(() => {
    if (!open || html !== null) return;
    let gone = false;
    highlight(source).then(
      (h) => {
        if (!gone) setHtml(h);
      },
      () => {},
    );
    return () => {
      gone = true;
    };
  }, [open, html, source]);

  const lines = source.split("\n");
  return (
    <details onToggle={(e) => setOpen(e.currentTarget.open)} className="group/script">
      <summary className="inline-flex cursor-pointer list-none items-center gap-1 rounded text-xs text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring [&::-webkit-details-marker]:hidden">
        <ChevronRight
          aria-hidden
          className="size-3 transition-transform group-open/script:rotate-90"
        />
        The script, {plural(lines.length, "line")}
      </summary>
      <div
        data-script
        data-highlighted={html !== null ? "" : undefined}
        className="script-lines relative mt-1.5 max-h-[32rem] overflow-y-auto rounded-md bg-sheet py-2.5 pr-2.5 font-mono text-xs leading-relaxed shadow-[inset_0_0_0_1px_var(--color-rule)]"
      >
        {html !== null ? (
          // biome-ignore lint/security/noDangerouslySetInnerHtml: shiki's output, which escapes the script's every character
          <div dangerouslySetInnerHTML={{ __html: html }} />
        ) : (
          <pre>
            <code>
              {lines.map((line, i) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: a line is its number
                <span key={i} className="line">
                  {line}
                </span>
              ))}
            </code>
          </pre>
        )}
      </div>
    </details>
  );
}
