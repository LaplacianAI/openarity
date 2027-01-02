/**
 * One run, read in full: what it was asked, what it answered, and the steps
 * it took to get there, followed live while it is still running.
 *
 * Everything shown here came from a person, a model or a tool. It is rendered
 * as React text — or, for the answer alone, as markdown with raw HTML off —
 * and never as markup.
 */
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  AlertTriangle,
  ArrowRight,
  ArrowUpLeft,
  CheckCircle2,
  ChevronRight,
  Circle,
  CircleDot,
  type Clock,
  Loader2,
  Users,
  Wrench,
  XCircle,
} from "lucide-react";
import { type ReactNode, useEffect, useMemo, useRef, useState } from "react";

import { cancelRun, followRunEvents, getRun } from "@/api";
import type { Run, RunEvent, RunWaitingFor, SessionChain } from "@/api/types";
import { CopyId } from "@/components/facts";
import { ChainFacts } from "@/components/handovers/chain-facts";
import { HandoverMarks } from "@/components/handovers/marks";
import { NO_CHAINS, useSessionChains } from "@/components/handovers/use-session-chains";
import { Markdown } from "@/components/markdown";
import { OutcomeLine } from "@/components/run-outcome";
import { ScriptCard } from "@/components/script-card";
import { StartedBy } from "@/components/started-by";
import { InBackground, isLive, LiveBadge, StatusPill as RunStatus } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { budgetOf, shortTokens } from "@/lib/budget";
import { duration, fileSize, plural } from "@/lib/format";
import { markFound } from "@/lib/found";
import { type HandedPost, handedPost, handoversById, handsOver } from "@/lib/handovers";
import { explainRunError } from "@/lib/run-error";
import {
  argumentPairs,
  type Compaction,
  delegateReport,
  type FetchedPage,
  fetchedPage,
  type GraphHit,
  graphHits,
  groupTrace,
  type PlanItem,
  type PlanStatus,
  pretty,
  type SearchResults,
  type Step,
  searchResults,
  stepsOf,
  type ToolCall,
  type Trace,
  type TraceAsk,
  type TraceDecision,
  type TracePrompt,
  type TraceReport,
} from "@/lib/run-trace";
import { cn } from "@/lib/utils";
import { runStatusWord, waitingOn } from "@/lib/waiting";

/* ----------------------------------------------------------------- status */

export { isLive, StatusPill as RunStatus } from "@/components/status";

/* ------------------------------------------------------------------ format */

export function tokens(n: number): string {
  return `${n.toLocaleString("en-US")} token${n === 1 ? "" : "s"}`;
}

/**
 * The line under a run's title that answers what the screen is for: where the
 * run failed, or which step its tokens went to. Null while it runs, and when
 * there is nothing the trace would not show at a glance.
 */
export function runFinding(run: Run, trace: Trace): string | null {
  const status = trace.finished?.status || run.status;
  const steps = stepsOf(trace);
  // As the trace numbers them: the agent's count, else the position.
  const numberOf = (i: number) => steps[i]?.number ?? i + 1;

  if (status === "failed") {
    const at = steps.findIndex((st) => st.calls.some((c) => c.result?.error));
    if (at >= 0) {
      const call = steps[at]?.calls.find((c) => c.result?.error);
      return `Failed at step ${numberOf(at)}, in ${call?.name}.`;
    }
    return steps.length > 0
      ? `Failed at step ${numberOf(steps.length - 1)}.`
      : "Failed before its first step.";
  }
  if (status !== "succeeded" || steps.length < 2) return null;

  const total = steps.reduce((n, st) => n + st.usage.total, 0);
  if (total === 0) return null;
  let most = 0;
  steps.forEach((st, i) => {
    if (st.usage.total > (steps[most]?.usage.total ?? 0)) most = i;
  });
  const share = Math.round(((steps[most]?.usage.total ?? 0) / total) * 100);
  return `Step ${numberOf(most)} spent ${share}% of the tokens.`;
}

/** Ticks once a second while `on`, so a live duration counts up. */
function useNow(on: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!on) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [on]);
  return now;
}

/* ----------------------------------------------------------------- stream */

/** What has been read of a run's stream, kept across mounts. */
type Followed = { events: RunEvent[]; ended: boolean };

/**
 * Follows a run's events for as long as this is mounted on that run. Choosing
 * another run or leaving the page aborts the stream: a running run's stream
 * otherwise stays open for as long as the run does.
 *
 * What was read is kept in the query cache under the run, so mounting the
 * same run again does not start its trace over: a run whose stream has ended
 * is shown from the cache and not followed again, and one still going is
 * followed on from the last event seen.
 */
export function useRunEvents(teamId: string, runId: string, onEnded: () => void) {
  const qc = useQueryClient();
  const key = useMemo(() => ["run-events", teamId, runId], [teamId, runId]);
  const [events, setEvents] = useState<RunEvent[]>(
    () => qc.getQueryData<Followed>(key)?.events ?? [],
  );
  const [failed, setFailed] = useState<string | null>(null);

  // A ref, because onEnded is a fresh closure every render and restarting the
  // stream for it would replay every event.
  const onEndedRef = useRef(onEnded);
  onEndedRef.current = onEnded;

  useEffect(() => {
    const held = qc.getQueryData<Followed>(key) ?? { events: [], ended: false };
    setEvents(held.events);
    setFailed(null);
    if (held.ended) return;

    const abort = new AbortController();
    let read = held.events;
    const last = read.at(-1)?.seq ?? null;
    followRunEvents(
      teamId,
      runId,
      (e) => {
        read = [...read, e];
        qc.setQueryData<Followed>(key, { events: read, ended: e.kind === "end" });
        setEvents(read);
        if (e.kind === "end") onEndedRef.current();
      },
      abort.signal,
      last,
    ).catch((err: unknown) => {
      // Aborted by this effect's own cleanup — another run was chosen, or
      // the page went away — which is not a failure to report.
      if (abort.signal.aborted) return;
      setFailed(err instanceof Error ? err.message : String(err));
    });
    return () => abort.abort();
  }, [qc, key, teamId, runId]);

  return { events, failed };
}

/* ----------------------------------------------------------------- detail */

/** A call's key: its id, the call made once a person approved it apart from the one that asked. */
function callKey(c: ToolCall, i: number): string {
  return c.id === null ? `n${i}` : c.afterApproval ? `${c.id}+approved` : c.id;
}

/** The tool a code-mode script runs through: its call is drawn as a script card. */
const RUN_CODE = "run_code";

/**
 * Scrolls to the call a link named, once, when it first appears in the trace,
 * and marks it so the eye finds it. The call's card opens itself (`focus`).
 * The first record of the id is the one asked about: a call a person approved
 * is made again under it.
 */
function useFoundCall(callId: string | undefined, trace: Trace) {
  const found = useRef<string | null>(null);
  // biome-ignore lint/correctness/useExhaustiveDependencies: run again as the trace grows, until the call is in it
  useEffect(() => {
    if (!callId || found.current === callId) return;
    const el = Array.from(document.querySelectorAll<HTMLElement>("[data-call-id]")).find(
      (e) => e.dataset.callId === callId,
    );
    if (!el) return;
    found.current = callId;
    const still = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
    markFound(el, { smooth: !still });
  }, [callId, trace]);
}

export function RunDetail({
  teamId,
  run,
  canCancel,
  onChanged,
  focusCall,
}: {
  teamId: string;
  run: Run;
  canCancel: boolean;
  /** The run's row is stale: it was cancelled, or its stream ended. */
  onChanged: () => void;
  /** A call to open and scroll to once it is in the trace: a request links to the call it asked about. */
  focusCall?: string | undefined;
}) {
  const { events, failed } = useRunEvents(teamId, run.id, onChanged);
  const live = isLive(run.status);
  const handedOver = handedCount(events);
  // A list leaves out how a run was judged, and the chain it is in; a single
  // run's read carries both, and is the page's own for a run it links to.
  const alone = useQuery({
    queryKey: ["runs", teamId, run.id],
    queryFn: () => getRun(teamId, run.id),
    staleTime: JUST_READ_MS,
  });
  // Read again once a live run ends, as it is judged only then, or first hands
  // work over, which begins its chain.
  const chained = handedOver > 0;
  const { refetch } = alone;
  const was = useRef({ live, chained });
  useEffect(() => {
    const before = was.current;
    was.current = { live, chained };
    if ((before.live && !live) || (live && chained && !before.chained)) void refetch();
  }, [live, chained, refetch]);
  const outcome = run.outcome ?? alone.data?.outcome;
  const from = alone.data?.handed_over_by ?? run.handed_over_by;
  const known = alone.data?.chain ?? run.chain;
  // Its chain goes on spending, and may be stopped, by runs that are not this
  // one: the conversation's read follows it, ahead of the run's own.
  const read = useSessionChains(
    teamId,
    run.session_id,
    known || chained ? `${run.id}:${run.status}:${handedOver}` : "",
  );
  const now = known ? read.chains.find((c) => c.id === known.id) : undefined;
  const chain =
    known && now
      ? { ...known, path: now.path, spent: now.spent, stopped_at: now.stopped_at }
      : known;
  return (
    <RunView
      teamId={teamId}
      run={{
        ...run,
        ...(outcome ? { outcome } : {}),
        ...(chain ? { chain } : {}),
        ...(from ? { handed_over_by: from } : {}),
      }}
      canCancel={canCancel}
      onChanged={onChanged}
      events={events}
      failed={failed}
      outcomeUnread={!live && !outcome && alone.isError}
      focusCall={focusCall}
      chains={read.chains}
    />
  );
}

/** A run read this recently is not read again as its trace opens. */
const JUST_READ_MS = 5000;

/** How many replies of a run handed work over, by its events. */
function handedCount(events: readonly RunEvent[]): number {
  return events.filter((e) => {
    const post = e.kind === "handed" ? handedPost(e.data) : null;
    return post !== null && handsOver(post);
  }).length;
}

/**
 * One run, drawn from the events read so far. Kept apart from the stream so
 * the states gallery can show every state of a run from fixtures.
 */
export function RunView({
  teamId,
  run,
  canCancel,
  onChanged,
  events,
  failed,
  outcomeUnread = false,
  focusCall,
  chains = NO_CHAINS,
}: {
  teamId: string;
  run: Run;
  canCancel: boolean;
  onChanged: () => void;
  events: RunEvent[];
  /** Why the stream could not be followed, if it could not. */
  failed: string | null;
  /** How the run was judged could not be read: said, not mistaken for "not judged". */
  outcomeUnread?: boolean;
  focusCall?: string | undefined;
  /** The conversation's chains, for what became of what this run handed over. */
  chains?: readonly SessionChain[];
}) {
  const known = useMemo(() => handoversById(chains), [chains]);
  const marks = (post: HandedPost) => (
    <HandoverMarks
      key={post.toolCallId ?? "last"}
      post={post}
      known={known}
      sessionId={run.session_id}
    />
  );
  const trace = useMemo(() => groupTrace(events, run.id), [events, run.id]);
  const live = isLive(run.status) && !trace.ended && !failed;
  const now = useNow(live);

  const steps = stepsOf(trace).length;
  // Until the stream has answered, the trace's figures are unknown, not zero.
  const reading = events.length === 0 && !failed;
  const delegates = [
    ...new Set(
      stepsOf(trace).flatMap((st) =>
        st.calls.flatMap((c) =>
          c.name === "delegate" && c.delegated?.agent ? [c.delegated.agent] : [],
        ),
      ),
    ),
  ];
  const spent = trace.usage.total > 0 ? trace.usage.total : run.input_tokens + run.output_tokens;
  const began = run.started_at ? Date.parse(run.started_at) : null;
  const took =
    began === null ? null : (run.finished_at ? Date.parse(run.finished_at) : now) - began;
  const error = run.error ?? (trace.finished?.error || null);
  const finding = runFinding(run, trace);
  useFoundCall(focusCall, trace);

  return (
    <article aria-label={`Run of ${run.agent}`} className="space-y-6">
      <header className="space-y-3">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 space-y-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="truncate text-lg font-semibold tracking-tight">{run.agent}</h2>
              <RunStatus
                status={run.status}
                word={runStatusWord(run.status, run.waiting_for)}
                pill
              />
              {run.hub ? (
                <span
                  data-hub
                  title="Started for the team: its hub answered"
                  className="rounded-full bg-card px-2 py-0.5 text-xs font-medium"
                >
                  hub
                </span>
              ) : null}
              {live ? <LiveBadge /> : null}
            </div>
            {finding ? (
              <p data-finding className="text-sm">
                {finding}
              </p>
            ) : null}
            <StartedBy trigger={run.trigger} teamId={teamId} className="text-sm" />
            <ChainFacts run={run} />
            {run.outcome ? (
              <OutcomeLine outcome={run.outcome} />
            ) : outcomeUnread ? (
              <p data-outcome-unread className="text-xs text-muted-foreground">
                How this run was judged could not be read.
              </p>
            ) : null}
            {delegates.length > 0 ? (
              <p
                data-delegates
                className="flex flex-wrap items-center gap-1 text-sm text-muted-foreground"
              >
                <Users aria-hidden className="size-3.5" />
                handed work to{" "}
                <span className="font-medium text-foreground">{delegates.join(", ")}</span>
              </p>
            ) : null}
            {run.parent_run_id ? (
              <ParentLink
                teamId={teamId}
                sessionId={run.session_id}
                parentId={run.parent_run_id}
                background={run.background === true}
              />
            ) : null}
            {run.builder ? (
              <Link
                to="/ui/build"
                search={{ session: run.session_id }}
                className="inline-flex items-center gap-1 text-sm underline underline-offset-4"
              >
                Continue in Builder
                <ArrowRight aria-hidden className="size-3.5" />
              </Link>
            ) : null}
            <dl className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-muted-foreground">
              <Meta label="Model">{reading ? "…" : trace.started?.model || "—"}</Meta>
              <Meta label="Steps">{reading ? "…" : steps}</Meta>
              <Meta label="Tokens">{spent.toLocaleString("en-US")}</Meta>
              <BudgetFact run={run} />
              <Meta label="Duration">{took === null ? "—" : duration(took)}</Meta>
              <Meta label="Run">
                <CopyId value={run.id} label="run id" />
              </Meta>
            </dl>
          </div>
          {isLive(run.status) && canCancel ? (
            <CancelButton key={run.id} teamId={teamId} run={run} onChanged={onChanged} />
          ) : null}
        </div>
        {trace.started && (trace.started.tools.length > 0 || trace.started.skills.length > 0) ? (
          <div className="flex flex-wrap items-center gap-1.5" data-testid="capabilities">
            {trace.started.pattern ? <Chip muted>{trace.started.pattern}</Chip> : null}
            {trace.started.tools
              .filter((t) => !trace.started?.found.includes(t))
              .map((t) => (
                <Chip key={`t-${t}`} icon={<Wrench aria-hidden className="size-3" />}>
                  {t}
                </Chip>
              ))}
            {trace.started.skills
              .filter((s) => !trace.started?.found.includes(s))
              .map((s) => (
                <Chip key={`s-${s}`} muted>
                  skill · {s}
                </Chip>
              ))}
            {trace.started.found.length > 0 ? (
              <>
                <span
                  data-testid="found-by-search"
                  className="ml-1 text-xs text-muted-foreground"
                  title="Not sent to the model: it searches the graph for one when it needs it, and loads it then."
                >
                  found by search
                </span>
                {trace.started.found.map((n) =>
                  trace.started?.skills.includes(n) ? (
                    <Chip key={`fs-${n}`} muted>
                      skill · {n}
                    </Chip>
                  ) : (
                    <Chip key={`ft-${n}`} muted icon={<Wrench aria-hidden className="size-3" />}>
                      {n}
                    </Chip>
                  ),
                )}
              </>
            ) : null}
          </div>
        ) : null}
      </header>

      <Section title="Input">
        <p data-input className="whitespace-pre-wrap break-words text-sm">
          {run.input}
        </p>
      </Section>

      {trace.plan ? (
        <Section title="Plan">
          <PlanList items={trace.plan} />
        </Section>
      ) : null}

      {run.output ? <Answer text={run.output} partial={run.status !== "succeeded"} /> : null}

      {error ? (
        <div
          role="alert"
          className="flex gap-2 rounded-lg bg-destructive/8 px-3 py-2 text-sm text-destructive"
        >
          <XCircle aria-hidden className="mt-0.5 size-4 shrink-0" />
          <RunErrorText raw={error} />
        </div>
      ) : null}

      <Section
        title="Trace"
        aside={
          failed ? null : trace.ended ? (
            <span className="sr-only">
              Ended{trace.ended.status ? `: ${trace.ended.status}` : ""}
            </span>
          ) : null
        }
      >
        {failed ? (
          <p role="alert" className="mb-3 text-sm text-destructive">
            Could not follow this run: {failed}
          </p>
        ) : null}
        <TraceView
          trace={trace}
          live={live}
          empty={reading}
          sessionId={run.session_id}
          focus={focusCall ?? null}
          marks={marks}
        />
      </Section>
    </article>
  );
}

/** Every reply a step made that named other agents, a script's included. */
function postsOf(calls: readonly ToolCall[]): HandedPost[] {
  return calls.flatMap((c) => [...(c.handed ? [c.handed] : []), ...postsOf(c.children)]);
}

/** Longer than this, an answer starts folded so the trace stays in reach. */
const ANSWER_FOLD = 1500;

function Answer({ text, partial = false }: { text: string; partial?: boolean }) {
  const long = text.length > ANSWER_FOLD;
  const [whole, setWhole] = useState(false);
  const folded = long && !whole;
  return (
    <Section title={partial ? "What it had when it stopped" : "Answer"}>
      {partial ? (
        <p data-partial className="mb-2 text-xs text-muted-foreground">
          It stopped at a limit before it finished. This is its latest summary, or its last words.
        </p>
      ) : null}
      <div
        data-answer
        data-folded={String(folded)}
        className={cn(
          "rounded-lg bg-card px-4 py-3",
          // Fades out at the fold, so the cut reads as more to come.
          folded &&
            "max-h-80 overflow-hidden [mask-image:linear-gradient(to_bottom,black_70%,transparent)]", // taste-skill-ignore: a mask fade on a fold, not a fill
        )}
      >
        <Markdown>{text}</Markdown>
      </div>
      {long ? (
        <Button variant="ghost" size="sm" className="mt-1 -ml-2" onClick={() => setWhole(!whole)}>
          <ChevronRight
            aria-hidden
            className={cn(
              "size-3.5 transition-transform",
              whole && "-rotate-90",
              !whole && "rotate-90",
            )}
          />
          {whole ? "Show less of the answer" : "Show the whole answer"}
        </Button>
      ) : null}
    </Section>
  );
}

/**
 * A delegate's run names the run that started it, read for its agent's name,
 * and says when it was started to work on alone.
 */
function ParentLink({
  teamId,
  sessionId,
  parentId,
  background,
}: {
  teamId: string;
  sessionId: string;
  parentId: string;
  background: boolean;
}) {
  const parent = useQuery({
    queryKey: ["runs", teamId, parentId],
    queryFn: () => getRun(teamId, parentId),
  });
  return (
    <Link
      to="/ui/sessions/$sessionId"
      params={{ sessionId }}
      search={{ tab: "runs", run: parentId }}
      className="inline-flex items-center gap-1 rounded text-xs text-muted-foreground underline-offset-4 hover:text-foreground hover:underline focus-visible:outline-2 focus-visible:outline-ring"
    >
      <ArrowUpLeft aria-hidden className="size-3" />
      delegated by {parent.data?.agent ?? "another run"}
      {background ? " in the background" : null}
    </Link>
  );
}

function Meta({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex items-center gap-1">
      <dt>{label}</dt>
      <dd className="font-medium text-foreground tabular-nums">{children}</dd>
    </div>
  );
}

/**
 * What the run spent of its budget, counted as providers bill, which is why
 * it is less than Tokens whenever the cache was read. Near the line it says
 * so in Ochre, past it in Brick, each with its icon and word.
 */
function BudgetFact({ run }: { run: Run }) {
  const b = budgetOf(run);
  if (!b) return null;
  const words = `${shortTokens(b.spent)} of ${shortTokens(b.budget)} · ${b.percent}%`;
  return (
    <div className="flex items-center gap-1" data-budget={b.state}>
      <dt>Budget</dt>
      <Tooltip>
        <TooltipTrigger asChild>
          <dd
            // biome-ignore lint/a11y/noNoninteractiveTabindex: the tooltip says how the budget counts, and a keyboard reader needs to reach it
            tabIndex={0}
            className={cn(
              "inline-flex items-center gap-1 rounded-sm font-medium tabular-nums focus-visible:outline-2 focus-visible:outline-ring",
              b.state === "near" && "text-waiting",
              b.state === "spent" && "text-failed",
            )}
          >
            {b.state === "near" ? <AlertTriangle aria-hidden className="size-3.5" /> : null}
            {b.state === "spent" ? <XCircle aria-hidden className="size-3.5" /> : null}
            <span className={b.state === "ok" ? "text-foreground" : undefined}>{words}</span>
            {b.state === "near" ? <span>nearly spent</span> : null}
            {b.state === "spent" ? <span>spent</span> : null}
          </dd>
        </TooltipTrigger>
        <TooltipContent>
          {b.spent.toLocaleString("en-US")} of {b.budget.toLocaleString("en-US")} tokens, counted as
          providers bill: a cached input token is a tenth of one.
        </TooltipContent>
      </Tooltip>
    </div>
  );
}

function CancelButton({
  teamId,
  run,
  onChanged,
}: {
  teamId: string;
  run: Run;
  onChanged: () => void;
}) {
  const cancel = useMutation({
    mutationFn: () => cancelRun(teamId, run.id),
    onSuccess: onChanged,
  });
  return (
    <div className="flex flex-col items-end gap-1">
      <Button
        variant="outline"
        size="sm"
        loading={cancel.isPending}
        onClick={() => cancel.mutate()}
        aria-label={`Cancel the run of ${run.agent}`}
      >
        Cancel
      </Button>
      {cancel.isError ? (
        <p role="alert" className="text-xs text-destructive">
          {cancel.error.message}
        </p>
      ) : null}
    </div>
  );
}

function Section({
  title,
  aside,
  children,
}: {
  title: string;
  aside?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section aria-label={title}>
      <div className="mb-2 flex items-center justify-between gap-3">
        <h3 className="text-sm font-medium">{title}</h3>
        {aside}
      </div>
      {children}
    </section>
  );
}

function Chip({
  children,
  icon,
  muted = false,
  title,
}: {
  children: ReactNode;
  icon?: ReactNode;
  muted?: boolean;
  title?: string;
}) {
  return (
    <span
      title={title}
      className={cn(
        "inline-flex max-w-full items-center gap-1 rounded-md px-1.5 py-0.5 font-mono text-xs",
        muted
          ? "text-muted-foreground shadow-[inset_0_0_0_1px_var(--color-rule)]"
          : "bg-card text-foreground",
      )}
    >
      {icon}
      <span className="truncate">{children}</span>
    </span>
  );
}

/* ------------------------------------------------------------------ trace */

function TraceView({
  trace,
  live,
  empty,
  sessionId,
  focus,
  marks,
}: {
  trace: Trace;
  live: boolean;
  empty: boolean;
  sessionId: string;
  focus: string | null;
  /** What became of what a reply handed over. */
  marks: (post: HandedPost) => ReactNode;
}) {
  if (empty) {
    return live ? (
      <p className="flex items-center gap-2 text-sm text-muted-foreground" role="status">
        <Loader2 aria-hidden className="size-3.5 animate-spin" />
        Waiting for the first step…
      </p>
    ) : (
      <div className="space-y-3" role="status" aria-label="Reading the run's steps">
        <Skeleton className="h-5 w-40" />
        <Skeleton className="h-10 w-full" />
        <Skeleton className="h-10 w-4/5" />
      </div>
    );
  }
  // Each step's bar is its tokens against the run's largest step.
  const most = Math.max(1, ...stepsOf(trace).map((st) => st.usage.total));
  let numbered = 0;
  return (
    <ol className="relative space-y-5">
      {trace.items.map((item, i) => {
        const key = `${item.type}-${i}`;
        switch (item.type) {
          case "step":
            numbered += 1;
            return (
              <StepView
                key={key}
                step={item.step}
                index={item.step.number ?? numbered}
                share={item.step.usage.total / most}
                model={trace.started?.model ?? ""}
                live={live}
                last={i === trace.items.length - 1}
                sessionId={sessionId}
                focus={focus}
                marks={marks}
              />
            );
          case "resumed":
            return (
              <Note key={key} kind="resumed">
                Resumed with {item.messages} earlier message{item.messages === 1 ? "" : "s"}
              </Note>
            );
          case "plan":
            return (
              <Note key={key} kind="plan">
                <span className="font-medium text-foreground">Plan</span>
                <div className="mt-1">
                  <PlanList items={item.items} />
                </div>
              </Note>
            );
          case "unavailable":
            return (
              <Note key={key} kind="tool_unavailable" warn>
                <span className="font-medium text-foreground">{item.name}</span> was unavailable:{" "}
                {item.reason}
              </Note>
            );
          case "compacted":
            return <CompactedNote key={key} compaction={item.compaction} />;
          case "wrap_up":
            return (
              <Note key={key} kind="wrap_up" warn>
                <span className="font-medium text-foreground">Wrapping up</span>:{" "}
                {wrapUpWords(item.reason)}
              </Note>
            );
          case "skipped":
            return (
              <Note key={key} kind="skipped" warn>
                <span className="font-medium text-foreground">{skippedWords(item.what)}</span>:{" "}
                {item.reason}
              </Note>
            );
          case "requested":
            return (
              <Note key={key} kind="approval_requested" warn>
                <span className="font-medium text-foreground">Asked a person</span> before calling{" "}
                <span className="font-mono text-foreground">{item.request.tool}</span>
                {item.request.class ? ` (${item.request.class})` : ""}
                {item.request.code ? (
                  <>
                    , code <span className="font-mono text-foreground">{item.request.code}</span>
                  </>
                ) : null}
                {item.request.summary ? (
                  <span className="mt-0.5 block whitespace-pre-wrap">{item.request.summary}</span>
                ) : null}
              </Note>
            );
          case "decided":
            return (
              <Note key={key} kind="approval_decided">
                <span className="font-medium text-foreground">{decidedWords(item.decision)}</span>
                {decidedWhere(item.decision)}
              </Note>
            );
          case "waiting":
            return <WaitingNote key={key} reason={item.reason} said={item.said} />;
          case "reported":
            return <ReportedNote key={key} report={item.report} sessionId={sessionId} />;
          case "prompted":
            return <PromptedNote key={key} prompt={item.prompt} sessionId={sessionId} />;
          case "sent":
            return (
              <Note key={key} kind="file_sent">
                <span className="font-medium text-foreground">Sent the person a file</span>
                {item.filename ? (
                  <>
                    : <span className="break-all">{item.filename}</span>
                  </>
                ) : null}
                {` (${[item.mediaType, fileSize(item.size)].filter(Boolean).join(", ")})`}
                {item.caption ? (
                  <span className="mt-0.5 block whitespace-pre-wrap">{item.caption}</span>
                ) : null}
              </Note>
            );
          case "told":
            return (
              <Note key={key} kind="said">
                <span className="font-medium text-foreground">Told the person</span>
                <span className="mt-0.5 block whitespace-pre-wrap">{item.text}</span>
              </Note>
            );
          case "handed":
            return (
              <Note key={key} kind="handed">
                {marks(item.post)}
              </Note>
            );
          case "asked":
            return (
              <Note key={key} kind="asked">
                <span className="font-medium text-foreground">Asked the person</span>
                <span className="mt-0.5 block whitespace-pre-wrap">{item.text}</span>
              </Note>
            );
          case "answered":
            return (
              <Note key={key} kind="answered">
                <span className="font-medium text-foreground">
                  {item.status === "answered"
                    ? "The person answered"
                    : item.status === "expired"
                      ? "Nobody answered in time"
                      : "The question was no longer asked"}
                </span>
              </Note>
            );
          default:
            return (
              <Note key={key} kind={item.event.kind}>
                <Unknown event={item.event} />
              </Note>
            );
        }
      })}
      {trace.finished ? (
        <Note kind="finished" warn={Boolean(trace.finished.error)}>
          Finished: <span className="font-medium text-foreground">{trace.finished.status}</span>
        </Note>
      ) : null}
    </ol>
  );
}

function decidedWords(d: TraceDecision): string {
  if (d.superseded) return "Request set aside: the person wrote again";
  switch (d.decision) {
    case "approved":
      return d.scope === "run" ? "Approved for this run" : "Approved";
    case "denied":
      return "Declined";
    case "expired":
      return "Request expired";
    case "cancelled":
      return "Request cancelled";
    default:
      return `Request ${d.decision}`;
  }
}

function decidedWhere(d: TraceDecision): string {
  const parts = [d.via === "sweep" ? "by the brain" : d.via ? `via ${d.via}` : ""].filter(Boolean);
  return parts.length > 0 ? `, ${parts.join(" ")}` : "";
}

/** The failure in a sentence; the brain's own words behind a disclosure, when they differ. */
function RunErrorText({ raw }: { raw: string }) {
  const { said, details } = explainRunError(raw);
  return (
    <div className="min-w-0 space-y-1">
      <p className="whitespace-pre-wrap break-words">{said}</p>
      {details ? (
        <details className="text-xs">
          <summary className="cursor-pointer select-none underline-offset-4 hover:underline">
            Show the details
          </summary>
          <p className="mt-1 whitespace-pre-wrap break-words text-foreground/80">{details}</p>
        </details>
      ) : null}
    </div>
  );
}

/** Tokens as a person reads them: 101k, 950. */
function approxTokens(n: number): string {
  return n >= 1000 ? `${Math.round(n / 1000)}k` : String(n);
}

function CompactedNote({ compaction: c }: { compaction: Compaction }) {
  if (c.error) {
    return (
      <Note kind="compacted" warn>
        <span className="font-medium text-foreground">Compaction failed</span>, the request went out
        whole: {c.error}
      </Note>
    );
  }
  const parts = [
    c.folded > 0 ? `${plural(c.folded, "message")} folded` : "",
    c.cleared > 0 ? `${plural(c.cleared, "old result")} cleared` : "",
  ].filter(Boolean);
  return (
    <Note kind="compacted">
      <span className="font-medium text-foreground">Compacted</span>: {parts.join(", ")} (≈
      {approxTokens(c.before)} → {approxTokens(c.after)} tokens)
      {c.summary ? (
        <details className="mt-1">
          <summary className="cursor-pointer select-none underline-offset-4 hover:underline">
            Show the summary
          </summary>
          <p data-summary className="mt-1 whitespace-pre-wrap break-words text-foreground/80">
            {c.summary}
          </p>
        </details>
      ) : null}
    </Note>
  );
}

/** Why a run was asked to finish, as a person reads it. */
export function wrapUpWords(reason: string): string {
  switch (reason) {
    case "budget":
      return "token budget nearly spent";
    case "time":
      return "time nearly up";
    case "steps":
      return "steps nearly used up";
    case "stuck":
      return "it got no further";
    case "asked":
      return "its question waits for an answer";
    default:
      return "asked to finish";
  }
}

/** What a skipped step was, as a person reads it: the run kept going without it. */
export function skippedWords(what: string): string {
  switch (what) {
    case "critique":
      return "Self-review skipped, the answer kept";
    case "rewrite":
      return "Rewrite skipped, the answer before it kept";
    case "plan":
      return "Plan skipped, answered without one";
    default:
      return "A step was skipped";
  }
}

/** A link to another run of the session: "Open billing's run". */
function RunLink({
  sessionId,
  runId,
  agent,
  className,
}: {
  sessionId: string;
  runId: string;
  /** Whose run it is; a delegate the event did not name is "the delegate". */
  agent: string;
  className?: string;
}) {
  return (
    <Link
      to="/ui/sessions/$sessionId"
      params={{ sessionId }}
      search={{ tab: "runs", run: runId }}
      className={cn(
        "inline-flex w-fit items-center gap-1 rounded text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-ring",
        className,
      )}
    >
      Open {agent || "the delegate"}'s run
      <ChevronRight aria-hidden className="size-3" />
    </Link>
  );
}

/** A wait a person answers, as the trace words it; any other is "a person". */
const PERSON_IN_TRACE: Partial<Record<RunWaitingFor, string>> = {
  question: "the person's answer",
  approval: "a person's approval",
};

/** A run stopped until something comes: what for, and what it said about it. */
function WaitingNote({ reason, said }: { reason: RunWaitingFor | null; said: string }) {
  const person = (reason && PERSON_IN_TRACE[reason]) ?? "a person";
  return (
    <Note kind="waiting">
      <span className="font-medium text-foreground">Waiting for {waitingOn(reason, person)}</span>
      {said ? <span className="mt-0.5 block whitespace-pre-wrap">{said}</span> : null}
    </Note>
  );
}

/** A report the run read from a delegate it started in the background. */
function ReportedNote({ report, sessionId }: { report: TraceReport; sessionId: string }) {
  return (
    <Note kind="reported">
      <span className="font-medium text-foreground">
        Read {report.agent || "a delegate"}'s report
      </span>
      , from its work in the background
      {report.runId ? (
        <RunLink
          sessionId={sessionId}
          runId={report.runId}
          agent={report.agent}
          className="mt-0.5 flex"
        />
      ) : null}
    </Note>
  );
}

/**
 * A request a delegate in the background put to the person through this run.
 * The delegate waits for the answer; whether this run does is its own note.
 */
function PromptedNote({ prompt, sessionId }: { prompt: TracePrompt; sessionId: string }) {
  return (
    <Note kind="approval_prompted" warn>
      <span className="font-medium text-foreground">
        {prompt.agent || "A delegate"}, in the background, asked a person
      </span>
      {prompt.tool ? (
        <>
          {" "}
          before calling <span className="font-mono text-foreground">{prompt.tool}</span>
        </>
      ) : null}
      {prompt.code ? (
        <>
          , code <span className="font-mono text-foreground">{prompt.code}</span>
        </>
      ) : null}
      <span className="mt-0.5 block">It waits for the answer.</span>
      {prompt.runId ? (
        <RunLink
          sessionId={sessionId}
          runId={prompt.runId}
          agent={prompt.agent}
          className="mt-0.5 flex"
        />
      ) : null}
    </Note>
  );
}

function Note({
  kind,
  warn = false,
  children,
}: {
  kind: string;
  warn?: boolean;
  children: ReactNode;
}) {
  return (
    <li data-event={kind} className="flex gap-3 text-xs text-muted-foreground">
      <span className="flex w-6 shrink-0 justify-center pt-0.5">
        {warn ? (
          <AlertTriangle aria-hidden className="size-3.5 text-waiting" />
        ) : (
          <span aria-hidden className="mt-1.5 size-1.5 rounded-full bg-border-strong" />
        )}
      </span>
      <div className="min-w-0 flex-1 break-words">{children}</div>
    </li>
  );
}

function StepView({
  step,
  index,
  share,
  model,
  live,
  last,
  sessionId,
  focus,
  marks,
}: {
  step: Step;
  index: number;
  /** The model the run started on; a step names its own only when it differs. */
  model: string;
  /** This step's tokens as a share of the run's largest step, 0 to 1. */
  share: number;
  live: boolean;
  last: boolean;
  sessionId: string;
  focus: string | null;
  marks: (post: HandedPost) => ReactNode;
}) {
  return (
    <li
      data-step={index}
      className={cn(
        "relative flex gap-3",
        // A step that arrives while the run streams fades in; nothing else moves.
        live && "motion-safe:animate-in motion-safe:fade-in-0 motion-safe:duration-120",
      )}
    >
      {/* The timeline's rail, from this marker to the next. */}
      {!last ? (
        <span aria-hidden className="absolute top-7 bottom-[-1.25rem] left-3 w-px bg-rule" />
      ) : null}
      <span
        aria-hidden
        className="relative flex size-6 shrink-0 items-center justify-center rounded-full bg-card text-xs font-medium tabular-nums shadow-[inset_0_0_0_1px_var(--color-sheet-edge)]"
      >
        {index}
      </span>
      <div className="min-w-0 flex-1 space-y-2">
        <div className="flex min-h-6 flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <span className="font-medium">Step {index}</span>
          {step.usage.total > 0 ? (
            <span className="flex items-center gap-2">
              {/* One track for every step, so the bars compare. */}
              <span aria-hidden className="h-1.5 w-28 overflow-hidden rounded-full bg-rule sm:w-48">
                <span
                  data-bar
                  className={cn(
                    "block h-full rounded-full",
                    live && last ? "bg-running" : "bg-foreground/45",
                  )}
                  style={{ width: `${Math.max(2, Math.round(share * 100))}%` }}
                />
              </span>
              <span data-usage className="text-xs text-muted-foreground tabular-nums">
                {tokens(step.usage.total)}
              </span>
            </span>
          ) : null}
          {step.models.some((m) => m !== model) ? (
            <span className="truncate text-xs text-muted-foreground">{step.models.join(", ")}</span>
          ) : null}
        </div>
        {step.computer.length > 0 ? (
          <div data-event="device" className="break-words text-xs text-muted-foreground">
            <span className="font-medium text-foreground">On the person's computer</span>
            <span className="mt-0.5 block whitespace-pre-wrap font-mono">
              {step.computer.join("\n")}
            </span>
          </div>
        ) : null}
        {step.calls.length > 0 ? (
          <ul className="divide-y divide-rule rounded-lg bg-card">
            {step.calls.map((c, i) =>
              c.name === "delegate" ? (
                <DelegateCard key={callKey(c, i)} call={c} live={live} sessionId={sessionId} />
              ) : c.name === RUN_CODE ? (
                <ScriptCard
                  key={callKey(c, i)}
                  call={c}
                  live={live}
                  focus={focus}
                  renderCall={(child, j) => (
                    <ToolCallCard key={callKey(child, j)} call={child} live={live} focus={focus} />
                  )}
                  renderResult={(output) => <ResultView name={c.name} output={output} />}
                />
              ) : (
                <ToolCallCard key={callKey(c, i)} call={c} live={live} focus={focus} />
              ),
            )}
          </ul>
        ) : step.other.length === 0 && (step.computer.length === 0 || (live && last)) ? (
          <p className="text-xs text-muted-foreground">
            {live && last ? "Thinking…" : "No tools called."}
          </p>
        ) : null}
        {postsOf(step.calls).map(marks)}
        {step.other.map((e, i) => (
          <div key={e.seq ?? `o${i}`} data-event={e.kind} className="text-xs text-muted-foreground">
            <Unknown event={e} />
          </div>
        ))}
      </div>
    </li>
  );
}

function Unknown({ event }: { event: RunEvent }) {
  const raw = typeof event.data === "string" ? event.data : JSON.stringify(event.data);
  return (
    <div className="space-y-1">
      <span>
        <span className="font-mono">{event.kind}</span> event
      </span>
      <RawToggle raw={raw ?? ""} />
    </div>
  );
}

/* -------------------------------------------------------------- tool call */

const CHIP_MAX = 48;

function clipped(s: string, max: number): string {
  return s.length > max ? `${s.slice(0, max - 1)}…` : s;
}

/** The first `max` characters, cut where a line ends so no word or mark is split. */
function atLineEnd(s: string, max: number): string {
  if (s.length <= max) return s;
  const cut = s.lastIndexOf("\n", max);
  const head = cut > 0 ? s.slice(0, cut) : s.slice(0, s.lastIndexOf(" ", max));
  // A stop already there, even inside closing emphasis, is not doubled.
  return `${head.trimEnd().replace(/[.…]+([*_]*)$/, "$1")}…`;
}

function ToolCallCard({
  call,
  live,
  focus,
}: {
  call: ToolCall;
  live: boolean;
  focus: string | null;
}) {
  const result = call.result;
  // A call that asked a person was not made: what it answered says so, and is no failure.
  const asked = call.asked !== undefined && !call.afterApproval;
  const failed = Boolean(result?.error) && !asked;
  const pending = result === null;
  const pairs = call.arguments === null ? null : argumentPairs(call.arguments);

  return (
    <li
      data-call={call.name}
      data-call-id={call.id ?? undefined}
      data-state={pending ? "pending" : asked ? "asked" : failed ? "failed" : "done"}
      className="first:rounded-t-lg last:rounded-b-lg"
    >
      {/* Folded to its one line unless it failed or has not answered: the
          reader opens the step that matters, not every step. */}
      <details
        open={failed || pending || (focus !== null && focus === call.id && !call.afterApproval)}
        className="group"
      >
        <summary className="flex cursor-pointer list-none items-start gap-2 rounded-lg px-3 py-2 hover:bg-sheet/50 focus-visible:outline-2 focus-visible:outline-offset-[-2px] [&::-webkit-details-marker]:hidden">
          <ChevronRight
            aria-hidden
            className="mt-0.5 size-3.5 shrink-0 text-muted-foreground transition-transform group-open:rotate-90"
          />
          <div className="min-w-0 flex-1 space-y-1.5">
            <div className="flex items-center gap-2">
              <span className="font-mono text-xs font-medium">{call.name}</span>
              {failed ? (
                <span className="inline-flex items-center gap-1 text-xs text-destructive">
                  <XCircle aria-hidden className="size-3" /> failed
                </span>
              ) : null}
              {call.afterApproval ? (
                <span data-after-approval className="text-xs text-muted-foreground">
                  made once approved
                </span>
              ) : null}
              {call.truncated ? <span className="text-xs text-muted-foreground">(cut)</span> : null}
            </div>
            {asked && call.asked ? <AskedLine ask={call.asked} /> : null}
            {call.arguments === null ? null : pairs === null ? (
              <Chip muted title={call.arguments}>
                {clipped(call.arguments, CHIP_MAX * 2)}
              </Chip>
            ) : pairs.length > 0 ? (
              <div className="flex flex-wrap gap-1 group-[:not([open])]:max-h-6 group-[:not([open])]:overflow-hidden">
                {pairs.map(([k, v]) => (
                  <span
                    key={k}
                    data-arg={k}
                    title={v.length > CHIP_MAX ? v : undefined}
                    className="inline-flex max-w-full items-center rounded-md px-1.5 py-0.5 font-mono text-xs shadow-[inset_0_0_0_1px_var(--color-rule)]"
                  >
                    <span className="text-muted-foreground">{k}:</span>
                    <span className="ml-1 truncate">{clipped(v, CHIP_MAX)}</span>
                  </span>
                ))}
              </div>
            ) : null}
          </div>
          <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
            {pending ? (
              live ? (
                <span className="inline-flex items-center gap-1" role="status">
                  <Loader2 aria-hidden className="size-3 animate-spin" />
                  running
                </span>
              ) : (
                "no result"
              )
            ) : result.durationMs !== null ? (
              duration(result.durationMs)
            ) : null}
          </span>
        </summary>
        {result ? (
          <div className="pr-3 pb-2.5 pl-8.5">
            {asked && result.error ? (
              <p className="whitespace-pre-wrap break-words text-xs text-muted-foreground">
                {result.error}
              </p>
            ) : failed ? (
              <p className="whitespace-pre-wrap break-words font-mono text-xs text-destructive">
                {result.error}
              </p>
            ) : (
              <ResultView name={call.name} output={result.output} />
            )}
            {result.truncated ? (
              <p className="mt-1 text-xs text-muted-foreground">
                The brain cut this output at its size limit.
              </p>
            ) : null}
          </div>
        ) : null}
      </details>
    </li>
  );
}

/** Who a call asked before it could be made, and what came of it. */
function AskedLine({ ask }: { ask: TraceAsk }) {
  const d = ask.decision;
  return (
    <p data-asked className="text-xs text-muted-foreground">
      Asked a person
      {ask.request.code ? (
        <>
          {" · code "}
          <span className="font-mono text-foreground">{ask.request.code}</span>
        </>
      ) : null}
      {" · "}
      <RunStatus status={d === null ? "waiting" : askWord(d)} className="align-middle" />
    </p>
  );
}

function askWord(d: TraceDecision): string {
  return d.superseded ? "set aside" : d.decision || "answered";
}

const PREVIEW = 300;

/**
 * A `delegate` call: whom it went to and what it was asked, the child's run as
 * soon as the brain has started it, and the child's report once it is back.
 */
function DelegateCard({
  call,
  live,
  sessionId,
}: {
  call: ToolCall;
  live: boolean;
  sessionId: string;
}) {
  const result = call.result;
  const brief = call.arguments === null ? null : argumentPairs(call.arguments);
  const field = (k: string) => brief?.find(([key]) => key === k)?.[1] ?? "";
  const target = field("agent") || call.delegated?.agent || "";
  const objective = field("objective");
  const report = result && !result.error ? delegateReport(result.output) : null;
  const failed = Boolean(result?.error) || (report !== null && report.status !== "succeeded");
  const state = result === null ? "pending" : failed ? "failed" : "done";

  return (
    <li
      data-call={call.name}
      data-call-id={call.id ?? undefined}
      data-state={state}
      className="first:rounded-t-lg last:rounded-b-lg"
    >
      <div className="flex items-start gap-2 px-3 py-2">
        <Users
          aria-hidden
          className={cn(
            "mt-0.5 size-3.5 shrink-0",
            failed ? "text-failed" : "text-muted-foreground",
          )}
        />
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-mono text-xs font-medium">delegate</span>
            <span aria-hidden className="text-xs text-muted-foreground">
              →
            </span>
            <span data-target className="truncate text-sm font-medium">
              {target || "an agent it did not name"}
            </span>
            {call.delegated?.background ? <InBackground /> : null}
            {report ? <RunStatus status={report.status} /> : null}
            {call.truncated ? <span className="text-xs text-muted-foreground">(cut)</span> : null}
          </div>
          {objective ? (
            <p data-objective className="line-clamp-2 break-words text-xs text-muted-foreground">
              {clipped(objective, PREVIEW)}
            </p>
          ) : null}
          {call.delegated ? (
            <RunLink
              sessionId={sessionId}
              runId={call.delegated.runId}
              agent={call.delegated.agent || target}
              className="text-xs"
            />
          ) : null}
        </div>
        <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
          {result === null ? (
            live ? (
              <span className="inline-flex items-center gap-1" role="status">
                <Loader2 aria-hidden className="size-3 animate-spin" />
                working
              </span>
            ) : (
              "no result"
            )
          ) : result.durationMs !== null ? (
            duration(result.durationMs)
          ) : null}
        </span>
      </div>
      {result ? (
        <div className="pr-3 pb-2.5 pl-8.5">
          {result.error ? (
            <p className="whitespace-pre-wrap break-words font-mono text-xs text-destructive">
              {result.error}
            </p>
          ) : (
            <div className="space-y-1.5">
              {/* The child answers in markdown; raw HTML in it stays text. */}
              <div data-preview className="max-w-[75ch] text-muted-foreground">
                {(report ? report.body : result.output).trim() ? (
                  <Markdown
                    htmlAsText
                    className="text-xs [&_code]:text-xs [&_h1]:text-sm [&_h2]:text-sm [&_h3]:text-sm [&_h1,&_h2,&_h3]:mt-1 [&_h1,&_h2,&_h3]:mb-1 [&_h1,&_h2,&_h3]:font-medium [&_h1,&_h2,&_h3]:text-foreground"
                  >
                    {atLineEnd(report ? report.body : result.output, PREVIEW * 2)}
                  </Markdown>
                ) : (
                  <p className="text-xs">No answer.</p>
                )}
              </div>
              <RawToggle raw={result.output} />
            </div>
          )}
        </div>
      ) : null}
    </li>
  );
}

function ResultView({ name, output }: { name: string; output: string }) {
  const hits = name === "graph" ? graphHits(output) : null;
  if (hits) return <GraphResults hits={hits} raw={output} />;
  const found = name === "web_search" ? searchResults(output) : null;
  if (found) return <SearchList results={found} raw={output} />;
  const page = name === "web_fetch" ? fetchedPage(output) : null;
  if (page) return <PageView page={page} raw={output} />;
  if (output === "") return <p className="text-xs text-muted-foreground">No output.</p>;
  return (
    <div className="space-y-1.5">
      <p data-preview className="whitespace-pre-wrap break-words text-xs text-muted-foreground">
        {clipped(output, PREVIEW)}
      </p>
      <RawToggle raw={output} />
    </div>
  );
}

function RawToggle({ raw }: { raw: string }) {
  const [open, setOpen] = useState(false);
  return (
    <div>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="inline-flex items-center gap-1 rounded text-xs text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
      >
        <ChevronRight
          aria-hidden
          className={cn("size-3 transition-transform", open && "rotate-90")}
        />
        {open ? "Hide raw" : "Show raw"}
      </button>
      {open ? (
        <pre
          data-raw
          className="relative mt-1.5 max-h-80 overflow-auto rounded-md bg-sheet p-3 font-mono text-xs leading-relaxed shadow-[inset_0_0_0_1px_var(--color-rule)]"
        >
          {pretty(raw)}
        </pre>
      ) : null}
    </div>
  );
}

/* ------------------------------------------------------------ graph result */

function GraphResults({ hits, raw }: { hits: GraphHit[]; raw: string }) {
  return (
    <div className="space-y-2">
      {hits.length === 0 ? (
        <p className="text-xs text-muted-foreground">Nothing in reach matched.</p>
      ) : (
        <ol aria-label="Graph matches" className="divide-y divide-rule">
          {hits.map((h, i) => {
            const score = Math.min(1, Math.max(0, h.score));
            return (
              <li
                // biome-ignore lint/suspicious/noArrayIndexKey: ranked, and names may repeat across kinds
                key={i}
                data-hit={h.name}
                className="flex items-start gap-3 py-1.5 first:pt-0 last:pb-0"
              >
                <span className="w-4 shrink-0 pt-0.5 text-right text-xs text-muted-foreground tabular-nums">
                  {i + 1}
                </span>
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="rounded-md px-1.5 text-xs text-muted-foreground shadow-[inset_0_0_0_1px_var(--color-rule)]">
                      {h.kind}
                    </span>
                    <span className="truncate text-xs font-medium">{h.name}</span>
                  </div>
                  {h.description ? (
                    <p className="mt-0.5 line-clamp-2 text-xs text-muted-foreground">
                      {h.description}
                    </p>
                  ) : null}
                  {h.via.length > 0 ? (
                    <p data-via className="mt-0.5 text-xs text-muted-foreground">
                      via{" "}
                      {h.via.map((v, j) => (
                        <span key={`${v.kind}:${v.name}`}>
                          {j > 0 ? " › " : ""}
                          {v.kind} <span className="font-medium text-foreground">{v.name}</span>
                        </span>
                      ))}
                    </p>
                  ) : null}
                </div>
                <div className="flex w-24 shrink-0 items-center gap-2 pt-1">
                  <span aria-hidden className="h-1.5 flex-1 overflow-hidden rounded-full bg-rule">
                    <span
                      data-bar
                      className="block h-full rounded-full bg-foreground/45"
                      style={{ width: `${(score * 100).toFixed(1)}%` }}
                    />
                  </span>
                  <span className="font-mono text-xs tabular-nums">{h.score.toFixed(3)}</span>
                </div>
              </li>
            );
          })}
        </ol>
      )}
      <RawToggle raw={raw} />
    </div>
  );
}

/* ------------------------------------------------------------------- plan */

const PLAN: Record<PlanStatus, { icon: typeof Clock; word: string; tone: string }> = {
  pending: { icon: Circle, word: "pending", tone: "text-muted-foreground" },
  in_progress: { icon: CircleDot, word: "in progress", tone: "text-running" },
  done: { icon: CheckCircle2, word: "done", tone: "text-success" },
};

/** A plan as a checklist: each status an icon and its word, never colour alone. */
function PlanList({ items }: { items: PlanItem[] }) {
  if (items.length === 0) {
    return <p className="text-xs text-muted-foreground">The plan is empty.</p>;
  }
  return (
    <ul className="space-y-1">
      {items.map((item, i) => {
        const s = PLAN[item.status];
        const Icon = s.icon;
        return (
          <li
            // biome-ignore lint/suspicious/noArrayIndexKey: a plan is a list in order, and its steps may repeat
            key={i}
            data-status={item.status}
            className="flex items-start gap-2 text-sm"
          >
            <Icon aria-hidden className={cn("mt-0.5 size-3.5 shrink-0", s.tone)} />
            <span className="w-20 shrink-0 text-xs text-muted-foreground">{s.word}</span>
            <span
              className={cn(
                "min-w-0 break-words",
                item.status === "done" && "text-muted-foreground line-through",
              )}
            >
              {item.text}
            </span>
          </li>
        );
      })}
    </ul>
  );
}

/* ----------------------------------------------------------- search result */

/** The address a hit may link to: the web's only. Anything else is shown, never followed. */
function webURL(raw: string): string | null {
  try {
    const u = new URL(raw);
    return u.protocol === "https:" || u.protocol === "http:" ? u.href : null;
  } catch {
    return null;
  }
}

function SearchList({ results, raw }: { results: SearchResults; raw: string }) {
  return (
    <div className="space-y-2">
      {results.hits.length === 0 ? (
        <p className="text-xs text-muted-foreground">No results.</p>
      ) : (
        <ol aria-label="Search results" className="space-y-2">
          {results.hits.map((h, i) => {
            const href = webURL(h.url);
            const title = h.title || h.url;
            return (
              <li
                // biome-ignore lint/suspicious/noArrayIndexKey: ranked, and two pages may share a title
                key={i}
                data-result
                className="flex items-start gap-3"
              >
                <span className="w-4 shrink-0 pt-0.5 text-right text-xs text-muted-foreground tabular-nums">
                  {i + 1}
                </span>
                <div className="min-w-0 flex-1">
                  {href ? (
                    <a
                      href={href}
                      target="_blank"
                      rel="noopener noreferrer nofollow"
                      className="break-words text-xs font-medium text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-ring"
                    >
                      {title}
                    </a>
                  ) : (
                    <span className="break-words text-xs font-medium">{title}</span>
                  )}
                  <p className="truncate font-mono text-xs text-muted-foreground">{h.url}</p>
                  {h.snippet ? (
                    <p className="mt-0.5 line-clamp-2 break-words text-xs text-muted-foreground">
                      {h.snippet}
                    </p>
                  ) : null}
                </div>
              </li>
            );
          })}
        </ol>
      )}
      {results.cut ? (
        <p className="text-xs text-muted-foreground">
          The brain cut these results at their size limit.
        </p>
      ) : null}
      <RawToggle raw={raw} />
    </div>
  );
}

/* ------------------------------------------------------------ fetched page */

function sizeOf(text: string): string {
  const bytes = new TextEncoder().encode(text).length;
  return bytes < 1024 ? `${bytes} B` : `${Math.round(bytes / 1024)} KiB`;
}

/** A page web_fetch read: a link only to the web, and its markdown as text, folded away. */
function PageView({ page, raw }: { page: FetchedPage; raw: string }) {
  const [open, setOpen] = useState(false);
  const href = webURL(page.url);
  const title = page.title || page.url;
  return (
    <div className="space-y-1.5">
      <div className="min-w-0">
        {href ? (
          <a
            href={href}
            target="_blank"
            rel="noopener noreferrer nofollow"
            className="break-words text-xs font-medium text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-ring"
          >
            {title}
          </a>
        ) : (
          <span className="break-words text-xs font-medium">{title}</span>
        )}
        <p className="truncate font-mono text-xs text-muted-foreground">{page.url}</p>
        <p className="text-xs text-muted-foreground tabular-nums">
          {page.cut ? `${sizeOf(page.markdown)} · cut by the brain` : sizeOf(page.markdown)}
        </p>
      </div>
      <div>
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
          className="inline-flex items-center gap-1 rounded text-xs text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
        >
          <ChevronRight
            aria-hidden
            className={cn("size-3 transition-transform", open && "rotate-90")}
          />
          {open ? "Hide the page" : "Show the page"}
        </button>
        {open ? (
          <pre
            data-page-body
            className="relative mt-1.5 max-h-96 overflow-auto whitespace-pre-wrap break-words rounded-md bg-sheet p-3 font-mono text-xs leading-relaxed shadow-[inset_0_0_0_1px_var(--color-rule)]"
          >
            {page.markdown}
          </pre>
        ) : null}
      </div>
      <RawToggle raw={raw} />
    </div>
  );
}
