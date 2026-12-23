/** What a conversation's turns say of its hand-overs: the marks, where a turn came from, a stop. */
import { Link } from "@tanstack/react-router";
import { ArrowRightToLine, AtSign, Info } from "lucide-react";
import type { ReactNode } from "react";

import type { Handover, SessionChain } from "@/api/types";
import { Said } from "@/components/handovers/said";
import { toneOf } from "@/components/status";
import { moveFocusTo } from "@/lib/focus";
import { absoluteTime, plural } from "@/lib/format";
import { markFound } from "@/lib/found";
import { type CameFrom, type HandedPost, handsOver, type Mark, markOf } from "@/lib/handovers";
import { cn } from "@/lib/utils";
import { runStatusWord } from "@/lib/waiting";

/**
 * What became of each agent or person a reply called on, under the reply. `statusOf` is a
 * run's status where the page follows it live, ahead of the last read.
 */
export function HandoverMarks({
  post,
  known,
  sessionId,
  statusOf,
}: {
  post: HandedPost;
  known: ReadonlyMap<string, Handover>;
  sessionId: string;
  statusOf?: (runId: string) => string | undefined;
}) {
  return (
    <ul
      aria-label={handsOver(post) ? "Handed over" : "Called on"}
      className="mt-1.5 flex flex-wrap items-start gap-x-4 gap-y-1"
    >
      {post.names.map((n) => (
        <li
          key={`${n.handoverId ?? (n.person ? "person" : "mention")}:${n.to}`}
          className="min-w-0 max-w-full"
        >
          <MarkView mark={markOf(n, known)} sessionId={sessionId} statusOf={statusOf} />
        </li>
      ))}
    </ul>
  );
}

function MarkView({
  mark,
  sessionId,
  statusOf,
}: {
  mark: Mark;
  sessionId: string;
  statusOf?: ((runId: string) => string | undefined) | undefined;
}) {
  const runId = mark.kind === "started" || mark.kind === "joined" ? mark.runId : null;
  const Icon =
    mark.kind === "refused" || mark.kind === "untold"
      ? Info
      : mark.kind === "mentioned" || mark.kind === "notified"
        ? AtSign
        : ArrowRightToLine;
  const inside = (
    <>
      <Icon aria-hidden className="mt-px size-3.5 shrink-0" />
      <span className="min-w-0 break-words">{markWords(mark, statusOf)}</span>
    </>
  );
  const look = "flex min-w-0 items-start gap-1.5 text-xs text-muted-foreground";
  return runId ? (
    <Link
      data-handed-mark={mark.kind}
      to="/ui/sessions/$sessionId"
      params={{ sessionId }}
      search={{ tab: "runs", run: runId }}
      className={cn(
        look,
        "rounded underline-offset-4 hover:text-foreground hover:underline focus-visible:outline-2 focus-visible:outline-ring",
      )}
    >
      {inside}
    </Link>
  ) : (
    <span data-handed-mark={mark.kind} className={look}>
      {inside}
    </span>
  );
}

function markWords(m: Mark, statusOf?: (runId: string) => string | undefined): ReactNode {
  switch (m.kind) {
    case "handed":
      return `Handed to ${m.to}`;
    case "starting":
      return `Handed to ${m.to} · starting`;
    case "joined":
    case "started": {
      const status = (m.runId && statusOf?.(m.runId)) || m.status;
      const how = m.kind === "joined" ? " · joined its run" : "";
      if (!status) return `Handed to ${m.to}${how}`;
      return (
        <>
          Handed to {m.to}
          {how} · <span className={toneOf(status)}>{runStatusWord(status, null)}</span>
        </>
      );
    }
    case "refused":
      return `${m.to} did not take this up${because(m.reason)}`;
    case "mentioned":
      return `Mentioned ${m.to}, not handed over${because(m.reason)}`;
    case "untold":
      return `Mentioned ${m.to}${because(m.reason)}`;
    case "notified":
      return `Notified ${m.to}${because(m.reason)}`;
  }
}

function because(reason: string): string {
  return reason === "" ? "" : `: ${reason}`;
}

/** On the turn a hand-over started: whose reply did, linked to that turn, and its place in the chain. */
export function CameFromLine({
  from,
  shown,
}: {
  from: CameFrom;
  /** Whether the turn it came from is in the conversation, to go to. */
  shown: boolean;
}) {
  const { handover: h, of } = from;
  return (
    <span data-came-from className="inline-flex min-w-0 items-center gap-1">
      <ArrowRightToLine aria-hidden className="size-3.5 shrink-0" />
      <span className="min-w-0 break-words">
        Handed over by{" "}
        {h.from_run_id && shown ? (
          <button
            type="button"
            onClick={() => toTurn(h.from_run_id as string)}
            className="rounded font-medium text-foreground underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-ring"
          >
            {h.from_agent}
          </button>
        ) : (
          h.from_agent
        )}{" "}
        · {h.hop} of {of}
      </span>
    </span>
  );
}

/** How far under what stays at the top a turn gone to stops. */
const CLEAR_PX = 8;

/**
 * Brings a run's turn into view, clear of the chain's line where that stays
 * at the top, marks it, and moves the keyboard and a screen reader there: the
 * reader asked to go.
 */
function toTurn(runId: string) {
  const el = Array.from(document.querySelectorAll<HTMLElement>("[data-turn]")).find(
    (e) => e.dataset.turn === runId,
  );
  if (!el) return;
  // With no line over the conversation, the turn's own margin clears the header.
  const covered = coveredAtTop();
  el.style.scrollMarginTop = covered > 0 ? `${covered + CLEAR_PX}px` : "";
  const still = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
  markFound(el, { smooth: !still, block: "start" });
  moveFocusTo(el);
}

/** How much of the top the chains' lines hold as the conversation scrolls; 0 where they do not stay. */
function coveredAtTop(): number {
  const lines = document.querySelector<HTMLElement>("[data-chain-lines]");
  if (!lines) return 0;
  const { position, top } = getComputedStyle(lines);
  return position === "sticky" ? (Number.parseFloat(top) || 0) + lines.offsetHeight : 0;
}

/** After a stopped chain's last turn: who stopped it, when, and what never went out. */
export function StoppedLine({
  chain: c,
  nameOf,
}: {
  chain: SessionChain;
  nameOf: (userId: string) => string | null;
}) {
  const who = c.stopped_by ? nameOf(c.stopped_by) : null;
  const off = c.called_off;
  return (
    <Said data-chain-stopped>
      Chain stopped{who ? ` by ${who}` : ""}
      {c.stopped_at ? (
        <>
          {" "}
          at <time dateTime={c.stopped_at}>{absoluteTime(c.stopped_at)}</time>
        </>
      ) : null}
      .{off > 0 ? ` ${plural(off, "hand-over")} ${off === 1 ? "was" : "were"} called off.` : ""}
    </Said>
  );
}
