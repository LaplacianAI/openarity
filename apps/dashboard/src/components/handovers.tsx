/**
 * Hand-overs as the dashboard draws them: the mark under a reply that named
 * other agents, where a turn's work came from, the line over a conversation
 * whose chain is at work with its Stop, and the same facts on a run's page.
 */
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRightToLine, AtSign, ChevronRight, Info } from "lucide-react";
import { Fragment, type ReactNode, useEffect, useState } from "react";

import { listSessionChains, stopChain } from "@/api";
import { ApiError } from "@/api/client";
import type { ChainStopped, Handover, Run, SessionChain } from "@/api/types";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { shortTokens } from "@/lib/budget";
import { absoluteTime, plural } from "@/lib/format";
import { markFound } from "@/lib/found";
import {
  type CameFrom,
  calledOff,
  type HandedPost,
  type Mark,
  madeIn,
  markOf,
  shortPath,
} from "@/lib/handovers";
import { cn } from "@/lib/utils";
import { runStatusWord } from "@/lib/waiting";

/* ------------------------------------------------------------------- read */

/** How often a chain at work is read again: a refusal or a stop sends the page nothing. */
const AT_WORK_EVERY_MS = 10_000;
/** How long a signal must hold still before it is read on: a conversation opening replays many. */
const SETTLES_MS = 300;

export const chainsKey = (teamId: string, sessionId: string) => [
  "sessions",
  teamId,
  sessionId,
  "chains",
];

/**
 * A conversation's chains, read once something in it was handed over (an
 * empty `signal` is nothing, and reads nothing), again whenever `signal`
 * changes, and every ten seconds while one is at work or could not be read.
 */
export function useSessionChains(teamId: string, sessionId: string, signal: string) {
  const enabled = signal !== "";
  const query = useQuery({
    queryKey: chainsKey(teamId, sessionId),
    queryFn: () => listSessionChains(teamId, sessionId),
    enabled,
    refetchInterval: (q) =>
      q.state.status === "error" || q.state.data?.items.some((c) => c.at_work)
        ? AT_WORK_EVERY_MS
        : false,
  });
  const { refetch } = query;
  useEffect(() => {
    if (signal === "") return;
    const t = setTimeout(() => void refetch(), SETTLES_MS);
    return () => clearTimeout(t);
  }, [signal, refetch]);
  return query.data?.items ?? NO_CHAINS;
}

const NO_CHAINS: SessionChain[] = [];

/* ------------------------------------------------------------------ marks */

/** How a run's status reads in a mark: its own tone, always beside its word. */
const TONES: Record<string, string> = {
  queued: "text-waiting",
  waiting: "text-waiting",
  running: "text-running",
  succeeded: "text-succeeded",
  failed: "text-failed",
  cancelled: "text-cancelled",
};

/**
 * What became of each agent a reply named, under the reply. `statusOf` is a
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
    <ul aria-label="Handed over" className="mt-1.5 flex flex-wrap items-start gap-x-4 gap-y-1">
      {post.names.map((n) => (
        <li key={`${n.handoverId ?? "mention"}:${n.to}`} className="min-w-0 max-w-full">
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
    mark.kind === "refused" ? Info : mark.kind === "mentioned" ? AtSign : ArrowRightToLine;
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
      return `Handed to ${m.to} · joined its run`;
    case "started": {
      const status = (m.runId && statusOf?.(m.runId)) || m.status;
      if (!status) return `Handed to ${m.to}`;
      return (
        <>
          Handed to {m.to} · <span className={TONES[status]}>{runStatusWord(status, null)}</span>
        </>
      );
    }
    case "refused":
      return `${m.to} did not take this up${because(m.reason)}`;
    case "mentioned":
      return `Mentioned ${m.to}, not handed over${because(m.reason)}`;
  }
}

function because(reason: string): string {
  return reason === "" ? "" : `: ${reason}`;
}

/** On the turn a hand-over started: whose reply did, linked to that turn, and its place in the chain. */
export function CameFromLine({ from }: { from: CameFrom }) {
  const { handover: h, of } = from;
  return (
    <span data-came-from className="inline-flex min-w-0 items-center gap-1">
      <ArrowRightToLine aria-hidden className="size-3.5 shrink-0" />
      <span className="min-w-0 break-words">
        Handed over by{" "}
        {h.from_run_id ? (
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

/** Brings a run's turn into view and marks it, as a link to a call does. */
function toTurn(runId: string) {
  const el = Array.from(document.querySelectorAll<HTMLElement>("[data-turn]")).find(
    (e) => e.dataset.turn === runId,
  );
  if (!el) return;
  const still = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
  markFound(el, { smooth: !still, block: "start" });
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
  const off = calledOff(c);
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

function Said({ children, ...props }: { children: ReactNode; "data-chain-stopped"?: boolean }) {
  return (
    <p {...props} className="flex items-start gap-1.5 text-xs text-muted-foreground">
      <Info aria-hidden className="mt-px size-3.5 shrink-0" />
      <span className="min-w-0 break-words">{children}</span>
    </p>
  );
}

/* ------------------------------------------------------------- chain line */

/**
 * Over a conversation, a line for each chain at work: who it went through,
 * how far it may go, what it has spent, and Stop for whoever may run things.
 * What a stop came to stays until the next chain, as the line it was pressed
 * on goes with its chain.
 */
export function ChainLines({
  teamId,
  sessionId,
  chains,
  canStop,
  className,
}: {
  teamId: string;
  sessionId: string;
  chains: readonly SessionChain[];
  canStop: boolean;
  className?: string;
}) {
  const [came, setCame] = useState<{ chain: string; words: string } | null>(null);
  const atWork = chains.filter((c) => c.at_work);
  // Said of the newest chain only: another begun since is a new matter.
  const note = came && chains[0]?.id === came.chain ? came.words : null;
  if (atWork.length === 0 && !note) return null;
  return (
    <div className={cn("space-y-2", className)}>
      {atWork.map((c) => (
        <ChainLine
          key={c.id}
          teamId={teamId}
          sessionId={sessionId}
          chain={c}
          canStop={canStop}
          onCame={(words) => setCame(words ? { chain: c.id, words } : null)}
        />
      ))}
      {note ? (
        <div role="status">
          <Said>{note}</Said>
        </div>
      ) : null}
    </div>
  );
}

const PART_WAY =
  "The chain is stopped, but one of its runs could not be asked to end. Stop again to ask it.";
const NOTHING_LEFT = "Nothing was left to stop: every run of the chain had ended.";
const UNTOLD = "The chain is stopped, but its chat could not be told.";

/** What a stop came to that the line does not show by itself; empty when it went as asked. */
function cameTo(s: ChainStopped): string {
  return s.untold && !s.part_way ? UNTOLD : "";
}

function ChainLine({
  teamId,
  sessionId,
  chain: c,
  canStop,
  onCame,
}: {
  teamId: string;
  sessionId: string;
  chain: SessionChain;
  canStop: boolean;
  onCame: (words: string) => void;
}) {
  const made = madeIn(c);
  const winding = c.stopped_at !== null && !c.stoppable;
  return (
    <section
      aria-label="The chain at work"
      data-chain={winding ? "stopping" : "at-work"}
      className="space-y-1.5 rounded-lg bg-card px-3 py-2"
    >
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted-foreground">
        <span className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1">
          <span className="font-medium text-foreground">Chain</span>
          <AgentPath path={shortPath(c.path)} whole={c.path} />
        </span>
        <span className="flex items-center gap-2">
          <span aria-hidden className="flex flex-wrap gap-1">
            {Array.from({ length: c.max_handovers }, (_, i) => (
              <span
                // biome-ignore lint/suspicious/noArrayIndexKey: the dots are places in a row and nothing else
                key={i}
                className={cn(
                  "size-1.5 rounded-full",
                  i < made ? "bg-running" : "bg-border-strong",
                )}
              />
            ))}
          </span>
          <span className="tabular-nums">
            {made} of {plural(c.max_handovers, "hand-over")}
          </span>
        </span>
        <span className="flex items-center gap-2">
          <span aria-hidden className="h-1.5 w-16 overflow-hidden rounded-full bg-border-strong">
            <span
              className="block h-full rounded-full bg-foreground/45"
              style={{ width: `${Math.min(100, Math.round((c.spent / c.budget) * 100))}%` }}
            />
          </span>
          <span className="tabular-nums">
            {shortTokens(c.spent)} of {shortTokens(c.budget)} tokens
          </span>
        </span>
        {canStop && c.run_id ? (
          <StopChain
            teamId={teamId}
            sessionId={sessionId}
            runId={c.run_id}
            winding={winding}
            onCame={onCame}
          />
        ) : null}
      </div>
      {c.stopped_at !== null && c.stoppable ? (
        <p role="alert" className="text-xs text-destructive">
          {canStop ? PART_WAY : "The chain is stopped, but one of its runs is still going."}
        </p>
      ) : null}
    </section>
  );
}

/** Stop, asked once: it ends runs other people may be watching. */
function StopChain({
  teamId,
  sessionId,
  runId,
  winding,
  onCame,
}: {
  teamId: string;
  sessionId: string;
  runId: string;
  winding: boolean;
  onCame: (words: string) => void;
}) {
  const qc = useQueryClient();
  const [asking, setAsking] = useState(false);
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);

  const stop = async () => {
    setPending(true);
    setProblem(null);
    try {
      onCame(cameTo(await stopChain(teamId, runId)));
      setAsking(false);
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        onCame(NOTHING_LEFT);
        setAsking(false);
      } else {
        setProblem(err instanceof Error ? err.message : String(err));
      }
    }
    // Read before the button is let go, so it never offers a stop just made.
    await qc.invalidateQueries({ queryKey: chainsKey(teamId, sessionId) });
    setPending(false);
  };

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        aria-disabled={winding || pending || undefined}
        onClick={() => {
          if (winding || pending) return;
          setProblem(null);
          setAsking(true);
        }}
        className="w-full aria-disabled:cursor-default aria-disabled:opacity-60 max-md:h-11 md:ml-auto md:w-auto"
      >
        {winding || pending ? "Stopping…" : "Stop chain"}
      </Button>
      <Dialog open={asking} onOpenChange={(o) => !pending && setAsking(o)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Stop this chain?</DialogTitle>
            <DialogDescription>
              Every run at work in it ends within 15 seconds, and nothing more is handed over. What
              was already sent stays sent.
            </DialogDescription>
          </DialogHeader>
          {problem ? (
            <p role="alert" className="text-xs text-destructive">
              {problem}
            </p>
          ) : null}
          <DialogFooter>
            <Button variant="ghost" disabled={pending} onClick={() => setAsking(false)}>
              Keep going
            </Button>
            <Button variant="destructive" loading={pending} onClick={() => void stop()}>
              Stop chain
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

/** A chain's agents in order, a chevron between; null is those left out, named in the title. */
function AgentPath({
  path,
  whole,
}: {
  path: readonly (string | null)[];
  whole: readonly string[];
}) {
  return (
    <span
      className="inline-flex min-w-0 flex-wrap items-center gap-x-1"
      title={path.includes(null) ? whole.join(", ") : undefined}
    >
      {path.map((name, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: an agent may come twice, so its place is what tells it apart
        <Fragment key={i}>
          {i > 0 ? (
            <>
              <ChevronRight aria-hidden className="size-3 shrink-0" />
              <span className="sr-only">then</span>
            </>
          ) : null}
          <span className="max-w-40 truncate text-foreground">
            {name ?? `${whole.length - path.length + 1} more`}
          </span>
        </Fragment>
      ))}
    </span>
  );
}

/* ---------------------------------------------------------------- the run */

/** On a run's page: who handed it over, its place in the chain, and the budget they share. */
export function ChainFacts({ run }: { run: Run }) {
  const c = run.chain;
  if (!c) return null;
  const from = run.handed_over_by;
  return (
    <dl
      data-chain-facts
      className="grid grid-cols-1 gap-x-4 text-sm sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-y-1"
    >
      {from ? (
        <Fact label="Handed over by">
          {from.run_id ? (
            <Link
              to="/ui/sessions/$sessionId"
              params={{ sessionId: run.session_id }}
              search={{ tab: "runs", run: from.run_id }}
              className="rounded text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-ring"
            >
              {from.agent}
            </Link>
          ) : (
            from.agent
          )}
        </Fact>
      ) : null}
      <Fact label="Chain">
        <AgentPath path={c.path} whole={c.path} /> ·{" "}
        {c.hop > 0 ? `hand-over ${c.hop} of ${c.max_handovers}` : "it began here"}
        {c.stopped_at ? (
          <>
            {" "}
            · stopped <time dateTime={c.stopped_at}>{absoluteTime(c.stopped_at)}</time>
          </>
        ) : null}
      </Fact>
      <Fact label="Chain budget">
        <span className="tabular-nums">
          {c.spent.toLocaleString("en-US")} of {c.budget.toLocaleString("en-US")} tokens
        </span>
        , shared by its runs
      </Fact>
    </dl>
  );
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words max-sm:mb-2">{children}</dd>
    </>
  );
}
