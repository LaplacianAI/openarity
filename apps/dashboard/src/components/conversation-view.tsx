/**
 * A conversation read off its session's stream: what people said, and each
 * run as it thinks, calls tools, hands work on and answers.
 *
 * A run's working is open while it works and folds to one line when it ends,
 * so the answer stands alone; a reader who opened it keeps it open. The text
 * being written shows as it arrives, and the run's output replaces it once
 * the run has finished.
 */
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  ArrowRight,
  Check,
  ChevronRight,
  Clock,
  Loader2,
  MessageSquare,
  Users,
  X,
} from "lucide-react";
import { type ReactNode, type RefObject, useEffect, useMemo, useRef, useState } from "react";

import { getRun } from "@/api";
import type { Run, SessionChain, SessionEventFile } from "@/api/types";
import { AppInWords, AppView } from "@/components/app-view";
import { SentChip, SentMedia, SentPicture } from "@/components/file-chip";
import { CameFromLine, HandoverMarks, StoppedLine } from "@/components/handovers/marks";
import { Markdown } from "@/components/markdown";
import { RequestCard } from "@/components/request-card";
import { HubTag } from "@/components/run-table";
import { StartedBy } from "@/components/started-by";
import { InBackground, LiveBadge, StatusPill } from "@/components/status";
import { type Answering, SurfaceView } from "@/components/surface-view";
import { Mono } from "@/components/ui-bits";
import { fromStream } from "@/lib/approvals";
import { isPicture, playable } from "@/lib/attach";
import { replyLine } from "@/lib/conversation";
import { absoluteTime, duration } from "@/lib/format";
import type { FoundApp } from "@/lib/found";
import { cameFrom, type HandedPost, handoversById, stoppedAfter } from "@/lib/handovers";
import { explainRunError } from "@/lib/run-error";
import {
  appsIn,
  byTime,
  type Conversation,
  type Question,
  questionsIn,
  type RunTurn,
  readerOf,
  type Said,
  type Shown,
  type ShownApp,
  type Step,
  saying,
  shownIn,
  type Told,
  type ToolLine,
  toldIn,
  worked,
} from "@/lib/session-stream";
import { shownName } from "@/lib/shown-text";
import { parseSurface, writtenSince } from "@/lib/surface";
import type { AppAccess } from "@/lib/use-app-bridge";
import { cn } from "@/lib/utils";
import { runStatusWord, waitingOn, wokenByMessage } from "@/lib/waiting";

/** Longer than this, an answer is cut here and read whole in its run. */
const ANSWER_FOLD = 1200;
/** A tool's arguments, shown on one line, cut at this. */
const ARGS_MAX = 80;

export type People = {
  /** Who a member is as an author (memberAuthor), by user id; null for someone unknown. */
  nameOf: (userId: string) => string | null;
  /** The same by their account (memberAccount), for who approved something. */
  accountOf: (userId: string) => string | null;
  /** The signed-in user, whose messages read as "you". */
  me: string | null;
};

/** How the reader may answer what runs show here. */
export type Surfaces = {
  /** Who the reader is to the conversation has loaded: until it has, nothing is offered. */
  known: boolean;
  /** No run is at work or waiting: a choice starts its run again. */
  ended: boolean;
  /** The reader is the person this dashboard conversation is with, and may write in it. */
  mine: boolean;
  /** What anyone else reads in place of the controls: who answers, and where. */
  elsewhere: string;
  /** Where a choice made here was made, for its settled line: "" on the dashboard, " in Telegram". */
  where: string;
  /** Sends a choice on the surface named. */
  choose: (ref: string, options: number[]) => void;
  /** The positions being sent, by surface. */
  sending: Record<string, number[]>;
  /** Why a choice was not sent, by surface. */
  errors: Record<string, string>;
};

export function ConversationView({
  teamId,
  conversation: c,
  sessionId,
  rows,
  people,
  files,
  afterRun,
  surfaces,
  apps,
  found,
  chains = NO_CHAINS,
}: {
  /** The team, for answering the requests its runs make; without it they are shown, not answered. */
  teamId?: string;
  conversation: Conversation;
  sessionId: string;
  /**
   * The session's runs as listed, for what the stream does not carry: the
   * hub, what started one. Undefined until they are read.
   */
  rows: Run[] | undefined;
  people: People;
  /**
   * Downloads a file sent with a message, and fetches a picture's bytes to
   * draw or a clip's to play; without it, files are named only.
   */
  files?: SentFiles;
  /** What the page shows under a run besides its answer: the builder's proposal, on Build. */
  afterRun?: (runId: string) => ReactNode;
  /** How what runs show is answered here; without it, surfaces are drawn and not answered. */
  surfaces?: Surfaces;
  /** How tools' own screens are shown and used here; without it, a tool's words stand in. */
  apps?: AppAccess;
  /** A tool's screen to scroll to once it is drawn: a chat's link names one. */
  found?: FoundApp | undefined;
  /** The conversation's chains, for what became of what its runs handed over. */
  chains?: readonly SessionChain[];
}) {
  const handed = useMemo<HandedOver>(
    () => ({
      known: handoversById(chains),
      from: cameFrom(chains),
      stopped: stoppedAfter(chains),
    }),
    [chains],
  );
  const now = useClock(Object.values(c.runs).some((r) => r.status === "running"));
  // Who reads a message waiting now: one answer for every waiting message,
  // worked out only when one waits.
  const nextReader = Object.values(c.said).some((m) => m.pending) ? readerOf(c) : undefined;
  return (
    <ol className="space-y-5">
      {c.order.map((e) => {
        if (e.kind === "said") {
          return (
            <SaidTurn
              key={e.id}
              said={c.said[e.id] as Said}
              conversation={c}
              nextReader={nextReader}
              people={people}
              files={files}
            />
          );
        }
        const row = rows?.find((r) => r.id === e.id);
        return (
          <RunTurnView
            key={e.id}
            run={c.runs[e.id] as RunTurn}
            teamId={teamId}
            conversation={c}
            row={row}
            unlisted={rows !== undefined && !row}
            sessionId={sessionId}
            people={people}
            now={now}
            files={files}
            after={afterRun?.(e.id)}
            surfaces={surfaces}
            apps={apps}
            found={found}
            handed={handed}
          />
        );
      })}
    </ol>
  );
}

const NO_CHAINS: readonly SessionChain[] = [];

/** The conversation's hand-overs, as its turns look them up. */
type HandedOver = {
  known: ReturnType<typeof handoversById>;
  from: ReturnType<typeof cameFrom>;
  stopped: ReturnType<typeof stoppedAfter>;
};

/** What the page does with a file sent in the conversation: download it, or read its bytes to draw or play it. */
export type SentFiles = {
  open: (f: SessionEventFile) => void;
  load: (f: SessionEventFile, signal?: AbortSignal) => Promise<Blob>;
};

/** A file to show, keyed apart from its id: one file sent twice is two. */
export type SentFileItem = SessionEventFile & { key?: string };

/**
 * Files sent: pictures as tiles, sound and video as players, then the rest
 * as chips, each kind in the order sent. `who` names whose they are, for the lists' labels.
 */
export function SentFilesView({
  sent,
  files,
  who = "",
}: {
  sent: SentFileItem[];
  files?: SentFiles;
  who?: string;
}) {
  if (sent.length === 0) return null;
  // Without a way to read the bytes, every file is a chip.
  const pictures: SentFileItem[] = [];
  const media: { f: SentFileItem; kind: "audio" | "video" }[] = [];
  const others: SentFileItem[] = [];
  for (const f of sent) {
    const kind = files ? playable(f.media_type) : null;
    if (files && isPicture(f.media_type)) pictures.push(f);
    else if (kind) media.push({ f, kind });
    else others.push(f);
  }
  return (
    <div className="mt-2 space-y-1.5">
      {pictures.length > 0 && files ? (
        <ul aria-label={`Pictures${who} sent`} className="flex flex-wrap gap-1.5">
          {pictures.map((f) => (
            <li key={f.key ?? f.id}>
              <SentPicture
                id={f.id}
                name={f.filename}
                size={f.size}
                mediaType={f.media_type}
                load={(signal) => files.load(f, signal)}
                onOpen={() => files.open(f)}
              />
            </li>
          ))}
        </ul>
      ) : null}
      {media.length > 0 && files ? (
        <ul aria-label={`Sound and video${who} sent`} className="flex flex-wrap gap-1.5">
          {media.map(({ f, kind }) => (
            <li key={f.key ?? f.id} className="min-w-0">
              <SentMedia
                id={f.id}
                name={f.filename}
                size={f.size}
                mediaType={f.media_type}
                kind={kind}
                load={(signal) => files.load(f, signal)}
                onOpen={() => files.open(f)}
              />
            </li>
          ))}
        </ul>
      ) : null}
      {others.length > 0 ? (
        <ul aria-label={`Files${who} sent`} className="flex flex-wrap gap-1.5">
          {others.map((f) => (
            <li key={f.key ?? f.id} className="min-w-0">
              <SentChip
                name={f.filename}
                size={f.size}
                mediaType={f.media_type}
                onOpen={files ? () => files.open(f) : undefined}
              />
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

/** Ticks once a second while something is running, for how long it has worked. */
function useClock(running: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!running) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [running]);
  return now;
}

function SaidTurn({
  said: m,
  conversation: c,
  nextReader,
  people,
  files,
}: {
  said: Said;
  conversation: Conversation;
  /** The run a message waiting now is left for (readerOf), if any runs. */
  nextReader: RunTurn | undefined;
  people: People;
  files?: SentFiles;
}) {
  const mine = people.me !== null && m.userId === people.me;
  const name = mine ? "You" : people.nameOf(m.userId);
  const reader = m.readBy ? c.runs[m.readBy] : undefined;
  return (
    <li data-message={m.id} className="space-y-1.5">
      <div className="rounded-lg bg-card px-4 py-3">
        <div className="flex items-baseline justify-between gap-3 text-xs text-muted-foreground">
          {name ? (
            <span className="truncate text-sm font-medium text-foreground">{name}</span>
          ) : (
            <Mono className="truncate">{m.userId}</Mono>
          )}
          <time dateTime={m.at} className="shrink-0">
            {absoluteTime(m.at)}
          </time>
        </div>
        {/* A person typed this: it is shown as text, never parsed. */}
        {m.text !== "" ? (
          <p data-text className="mt-1 max-w-[75ch] whitespace-pre-wrap break-words text-sm">
            {m.text}
          </p>
        ) : null}
        <SentFilesView sent={m.files} files={files} />
      </div>
      {m.pending ? (
        <p
          data-state="pending"
          className="flex items-center gap-1.5 px-1 text-xs text-muted-foreground"
        >
          <Clock aria-hidden className="size-3.5 shrink-0 text-waiting" />
          <span>
            <span className="text-waiting">Waiting</span>
            {nextReader?.agent ? ` · ${nextReader.agent} reads it ${readsWhen(nextReader)}` : null}
          </span>
        </p>
      ) : reader ? (
        <p
          data-state="read"
          className="flex items-center gap-1.5 px-1 text-xs text-muted-foreground"
        >
          <Check aria-hidden className="size-3.5 shrink-0" />
          <span>Read by {reader.agent}</span>
        </p>
      ) : null}
    </li>
  );
}

/**
 * A run the list does not hold, read on its own once its turn is near the
 * screen: a long conversation's older runs are not read for nobody. Read
 * once, so only what never changes may be used of it: what started it and
 * whether the hub answered, not its status or its reply.
 */
function useUnlisted(
  at: RefObject<HTMLElement | null>,
  unlisted: boolean,
  teamId: string | undefined,
  id: string,
): Run | undefined {
  const near = useNear(at, unlisted && Boolean(teamId));
  return useQuery({
    queryKey: ["runs", teamId, id],
    queryFn: () => getRun(teamId as string, id),
    enabled: near,
    staleTime: Number.POSITIVE_INFINITY,
  }).data;
}

/**
 * A screen around what is seen. The conversation scrolls in a pane of its own
 * on a wide screen, where only scrollMargin reaches; on a narrow one the page
 * scrolls, where only rootMargin does. A browser without scrollMargin reads
 * once the turn is in view.
 */
const A_SCREEN_AROUND = { rootMargin: "100%", scrollMargin: "100%" };

/** True once it has come within a screen of view, while `watching`. */
function useNear(at: RefObject<HTMLElement | null>, watching: boolean): boolean {
  const [near, setNear] = useState(false);
  useEffect(() => {
    if (!watching || near || !at.current) return;
    const o = new IntersectionObserver(
      (es) => es.some((e) => e.isIntersecting) && setNear(true),
      A_SCREEN_AROUND,
    );
    o.observe(at.current);
    return () => o.disconnect();
  }, [at, watching, near]);
  return watching && near;
}

function RunTurnView({
  run,
  teamId,
  conversation: c,
  row,
  unlisted,
  sessionId,
  people,
  now,
  files,
  after,
  surfaces,
  apps,
  found,
  handed,
}: {
  run: RunTurn;
  teamId: string | undefined;
  conversation: Conversation;
  row: Run | undefined;
  /** The runs were read and this is not among them: an older page has it, or it began since. */
  unlisted: boolean;
  sessionId: string;
  people: People;
  now: number;
  files?: SentFiles;
  after?: ReactNode;
  surfaces?: Surfaces;
  apps?: AppAccess;
  found?: FoundApp | undefined;
  handed: HandedOver;
}) {
  const at = useRef<HTMLLIElement>(null);
  const own = useUnlisted(at, unlisted, teamId, run.id);
  const running = run.status === "running";
  const w = worked(c, run, now);
  const live = saying(run);
  // The step whose text is the answer is shown as the answer, not again in the working.
  const asked = requestsOf(c, run);
  const answerStep = [...run.steps].reverse().find((s) => s.text !== "")?.step ?? null;
  // What it told and what it showed, one list by time, as a channel has them.
  const said: (
    | { kind: "told"; told: Told }
    | { kind: "shown"; shown: Shown }
    | { kind: "app"; app: ShownApp }
  )[] = [
    ...toldIn(c, run).map((t) => ({ kind: "told" as const, told: t, at: t.at })),
    ...shownIn(c, run).map((x) => ({ kind: "shown" as const, shown: x, at: x.at })),
    ...appsIn(c, run).map((x) => ({ kind: "app" as const, app: x, at: x.at })),
  ].sort(byTime);
  const questions = questionsIn(c, run);
  const marks = (post: HandedPost | null) =>
    post ? (
      <HandoverMarks
        key={post.toolCallId ?? "last"}
        post={post}
        known={handed.known}
        sessionId={sessionId}
        statusOf={(id) => c.runs[id]?.status}
      />
    ) : null;
  const postOf = (t: Told) =>
    c.runs[t.runId]?.handed.find((p) => p.toolCallId === t.toolCallId) ?? null;
  // A post whose words the stream did not carry still says where its work went.
  const unsaid = run.handed.filter((p) => !run.told.some((t) => t.toolCallId === p.toolCallId));
  const from = handed.from.get(run.id);
  const stopped = handed.stopped.get(run.id);
  return (
    <li
      ref={at}
      data-turn={run.id}
      data-status={run.status}
      // Stops clear of the phone's header; under a chain's line, the jump makes more room.
      className="scroll-mt-14 space-y-2 focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring data-found:rounded-lg md:scroll-mt-2"
    >
      <StartedBy trigger={(row ?? own)?.trigger} teamId={teamId} />
      <div
        data-turn-head
        className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground"
      >
        <span className="min-w-0 truncate text-sm font-medium text-foreground">{run.agent}</span>
        {(row ?? own)?.hub ? <HubTag /> : null}
        {running ? (
          <LiveBadge />
        ) : (
          <StatusPill status={run.status} word={runStatusWord(run.status, run.waiting?.reason)} />
        )}
        {w.ms !== null && !running ? <span className="tabular-nums">{duration(w.ms)}</span> : null}
        {from ? (
          <CameFromLine
            from={from}
            shown={Boolean(from.handover.from_run_id && c.runs[from.handover.from_run_id])}
          />
        ) : null}
        <time dateTime={run.startedAt} className="ml-auto shrink-0">
          {absoluteTime(run.startedAt)}
        </time>
      </div>

      {w.steps > 0 || w.handed.length > 0 ? (
        <Working
          run={run}
          conversation={c}
          answerStep={answerStep}
          people={people}
          sessionId={sessionId}
          now={now}
        />
      ) : null}

      {said.length > 0 ? (
        // What it said and showed while it worked, before its answer, as a
        // channel sends it: a delegate's under its own name.
        <ul aria-label={`What ${run.agent} said and showed while it worked`} className="space-y-3">
          {said.map((e) =>
            e.kind === "told" ? (
              <li
                key={`${e.told.runId}:${e.told.toolCallId}`}
                data-told
                className="max-w-[75ch] text-sm"
              >
                {e.told.agent !== run.agent ? (
                  <span className="mb-0.5 block text-xs text-muted-foreground">{e.told.agent}</span>
                ) : null}
                <Markdown>{e.told.text}</Markdown>
                {marks(postOf(e.told))}
              </li>
            ) : e.kind === "app" ? (
              <li
                key={e.app.ref}
                ref={found?.ref === e.app.ref ? found.attach : undefined}
                data-shown-app
                data-app-ref={e.app.ref}
                // Where the link pointed, for anyone not seeing the mark. It
                // takes focus, so it is named (not read whole) and draws no
                // ring round the whole screen: the mark shows where it is
                // (outline-hidden: forced colours still draw one). Scrolled to
                // its head, it stays clear of the phone's 48px header.
                aria-current={found?.ref === e.app.ref ? "location" : undefined}
                aria-label={
                  found?.ref === e.app.ref
                    ? `Screen from ${shownName(e.app.tool) || "a tool"}`
                    : undefined
                }
                className={
                  found?.ref === e.app.ref
                    ? "scroll-mt-14 outline-hidden md:scroll-mt-4"
                    : undefined
                }
              >
                {e.app.agent !== run.agent ? (
                  <span className="mb-0.5 block text-xs text-muted-foreground">{e.app.agent}</span>
                ) : null}
                {apps ? (
                  <AppView app={e.app} calls={c.appCalls[e.app.ref] ?? []} apps={apps} />
                ) : (
                  <AppInWords app={e.app} />
                )}
              </li>
            ) : (
              <li key={`${e.shown.runId}:${e.shown.toolCallId}`} data-shown>
                {e.shown.agent !== run.agent ? (
                  <span className="mb-0.5 block text-xs text-muted-foreground">
                    {e.shown.agent}
                  </span>
                ) : null}
                <ShownView
                  shown={e.shown}
                  run={run}
                  conversation={c}
                  people={people}
                  surfaces={surfaces}
                />
              </li>
            ),
          )}
        </ul>
      ) : null}

      {unsaid.map(marks)}

      {questions.length > 0 ? (
        // What it asked, as the person reads it in their waiting message: a
        // delegate's under its own name, and how to answer one still open.
        <ul aria-label={`What ${run.agent} asked`} className="space-y-2">
          {questions.map((q) => (
            <li
              key={q.questionId}
              data-question={q.status}
              className="max-w-[75ch] border-l-2 border-waiting pl-3 text-sm"
            >
              {q.agent !== run.agent ? (
                <span className="mb-0.5 block text-xs text-muted-foreground">{q.agent} asks</span>
              ) : null}
              <p className="whitespace-pre-wrap break-words">{q.question}</p>
              <span className="mt-0.5 block text-xs text-muted-foreground">
                {questionState(q.status)}
              </span>
            </li>
          ))}
        </ul>
      ) : null}

      {run.files.length > 0 ? (
        // Above the answer, as a channel sends them: the file, then the words.
        <section aria-label={`Files ${run.agent} sent`}>
          <SentFilesView
            sent={run.files.map((s) => ({ ...s.file, key: s.toolCallId }))}
            files={files}
            who={` ${run.agent}`}
          />
          <ul className="mt-1 space-y-0.5 text-xs text-muted-foreground empty:hidden">
            {run.files.map((s) =>
              s.caption ? (
                <li key={s.toolCallId} className="whitespace-pre-wrap break-words">
                  {s.file.filename}: {s.caption}
                </li>
              ) : null,
            )}
          </ul>
        </section>
      ) : null}

      <div data-answer className="max-w-[75ch] text-sm">
        {run.status === "waiting" ? (
          // What it told the person, in its own words, as it would say a reply.
          <Markdown>
            {run.waiting?.said.trim() ||
              live ||
              `Waiting for ${waitingOn(run.waiting?.reason, "your answer")}.`}
          </Markdown>
        ) : running ? (
          live ? (
            <p data-live className="whitespace-pre-wrap break-words">
              {live}
              {/* Teal marks what is running; it holds still, as nothing but the Live dot breathes. */}
              <span
                aria-hidden
                className="ml-0.5 inline-block h-[1.1em] w-0.5 translate-y-[0.15em] bg-running"
              />
            </p>
          ) : (
            <p className="text-muted-foreground">Working on it…</p>
          )
        ) : (
          <Answer run={run} />
        )}
      </div>

      {teamId && asked.length > 0 ? (
        <ul aria-label="Tool approvals" className="space-y-2">
          {asked.map((id) => {
            const r = c.requests[id];
            return r ? (
              <li key={id}>
                <RequestCard
                  teamId={teamId}
                  request={fromStream(r)}
                  fetchFull
                  nameOf={(u) => (people.me === u ? "you" : people.accountOf(u))}
                />
              </li>
            ) : null;
          })}
        </ul>
      ) : null}
      {row ? <ReplyStatus run={row} /> : null}
      {after}
      <Link
        to="/ui/sessions/$sessionId"
        params={{ sessionId }}
        search={{ tab: "runs", run: run.id }}
        resetScroll={false}
        className="inline-flex items-center gap-1 rounded text-xs text-muted-foreground underline-offset-4 hover:text-foreground hover:underline focus-visible:outline-2 focus-visible:outline-ring"
      >
        {run.output.trim().length > ANSWER_FOLD
          ? "Read the whole answer in its trace"
          : "Open its trace"}
        <ArrowRight aria-hidden className="size-3" />
      </Link>
      {stopped ? <StoppedLine chain={stopped} nameOf={people.accountOf} /> : null}
    </li>
  );
}

/** A surface a run showed, answered by whoever may answer it here. */
function ShownView({
  shown,
  run,
  conversation: c,
  people,
  surfaces,
}: {
  shown: Shown;
  run: RunTurn;
  conversation: Conversation;
  people: People;
  surfaces?: Surfaces;
}) {
  const surface = parseSurface(shown.spec) ?? { root: null, asks: null };
  const ref = shown.surface;
  const chosen = ref ? c.choices[ref] : undefined;
  const answering: Answering =
    surfaces?.known && surfaces.mine && ref
      ? {
          kind: "yours",
          choose: (options) => surfaces.choose(ref, options),
          sending: surfaces.sending[ref] ?? null,
          error: surfaces.errors[ref] ?? null,
          restarts: surfaces.ended ? run.agent : null,
        }
      : { kind: "elsewhere", said: surfaces?.elsewhere ?? "" };
  return (
    <SurfaceView
      surface={surface}
      agent={shown.agent}
      answering={answering}
      settled={
        chosen
          ? {
              values: chosen.values,
              by:
                people.me !== null && chosen.userId === people.me
                  ? "You"
                  : (people.nameOf(chosen.userId) ?? "Someone"),
              at: chosen.at,
              where: surfaces?.where ?? "",
            }
          : null
      }
      fieldOpen={!writtenSince(c, shown.at)}
    />
  );
}

/** The requests a run made and those of the runs it handed work to, which its working folds away. */
function requestsOf(c: Conversation, run: RunTurn): string[] {
  return [
    ...run.requests,
    ...run.children.flatMap((id) => (c.runs[id] ? requestsOf(c, c.runs[id]) : [])),
  ];
}

function Answer({ run }: { run: RunTurn }) {
  const output = run.output.trim();
  if (output) {
    const folded = output.length > ANSWER_FOLD;
    return (
      <div
        className={cn(
          folded &&
            "max-h-60 overflow-hidden [mask-image:linear-gradient(to_bottom,black_70%,transparent)]", // taste-skill-ignore: a mask fade on a fold, not a fill
        )}
      >
        <Markdown>{output}</Markdown>
      </div>
    );
  }
  if (run.status === "failed") {
    return (
      <p className="rounded-lg bg-destructive/8 px-3 py-2 text-destructive">
        {run.error ? explainRunError(run.error).said : "It failed before answering."}
      </p>
    );
  }
  return (
    <p className="text-muted-foreground">
      {run.status === "cancelled"
        ? "Cancelled before it answered."
        : "It finished without an answer."}
    </p>
  );
}

/**
 * What a run did on its way to the answer, folded to one line. Open while
 * the run works; once it ends it folds, unless the reader opened it.
 */
function Working({
  run,
  conversation: c,
  answerStep,
  people,
  sessionId,
  now,
}: {
  run: RunTurn;
  conversation: Conversation;
  answerStep: number | null;
  people: People;
  sessionId: string;
  now: number;
}) {
  const running = run.status === "running";
  const [chosen, setChosen] = useState<boolean | null>(null);
  const open = chosen ?? running;
  const w = worked(c, run, now);
  const id = `working-${run.id}`;
  return (
    <div data-working={open ? "open" : "folded"}>
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setChosen(!open)}
        className="-ml-1 inline-flex min-h-7 max-w-full items-start gap-1 rounded px-1 py-1 text-left text-xs text-muted-foreground hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
      >
        <ChevronRight
          aria-hidden
          className={cn(
            "mt-px size-3.5 shrink-0 transition-transform duration-(--dur-press) ease-(--ease-out) motion-reduce:transition-none",
            open && "rotate-90",
          )}
        />
        <span className="min-w-0 break-words">{summary(w, running)}</span>
      </button>
      {/* 0fr to 1fr folds the height without measuring it; reduced motion skips the travel. */}
      <div
        id={id}
        className={cn(
          "grid transition-[grid-template-rows] duration-(--dur-dialog) ease-(--ease-out) motion-reduce:transition-none",
          open ? "grid-rows-[1fr]" : "grid-rows-[0fr]",
        )}
      >
        <div className="min-h-0 overflow-hidden" inert={!open}>
          <ol className="mt-1 ml-1.5 space-y-2.5 border-l border-rule pl-3">
            {run.steps.map((s) => (
              <StepLines
                key={s.step}
                step={s}
                answer={s.step === answerStep}
                conversation={c}
                people={people}
              />
            ))}
            {run.children.map((id) => {
              const child = c.runs[id];
              return child ? (
                <Handed key={id} child={child} sessionId={sessionId} now={now} conversation={c} />
              ) : null;
            })}
          </ol>
        </div>
      </div>
    </div>
  );
}

/** The line a working folds to. Its duration is in the run's header already. */
function summary(w: ReturnType<typeof worked>, running: boolean): string {
  const parts: string[] = [];
  if (running) parts.push(w.steps > 0 ? `Working · step ${w.steps}` : "Working");
  else if (w.steps > 0) parts.push(count(w.steps, "step"));
  if (w.tools > 0) parts.push(count(w.tools, "tool"));
  if (w.handed.length > 0) parts.push(`handed to ${w.handed.join(", ")}`);
  if (w.read > 0) parts.push(`read ${count(w.read, "message")}`);
  return parts.join(" · ") || "Worked";
}

function count(n: number, what: string): string {
  return `${n} ${what}${n === 1 ? "" : "s"}`;
}

function StepLines({
  step: s,
  answer,
  conversation: c,
  people,
}: {
  step: Step;
  answer: boolean;
  conversation: Conversation;
  people: People;
}) {
  const tools = s.tools.filter((t) => t.name !== "delegate");
  const said = answer ? "" : s.text.trim();
  if (!s.reasoning && !said && tools.length === 0 && s.read.length === 0) return null;
  return (
    <li data-step={s.step} className="space-y-1.5">
      {s.read.map((id) => {
        const m = c.said[id];
        const who =
          m && people.me !== null && m.userId === people.me ? "your message" : "a message";
        return (
          <Line key={id} icon={<MessageSquare aria-hidden className="size-3.5" />}>
            Read {who}
            {m ? <span className="text-foreground">: “{clip(m.text, ARGS_MAX)}”</span> : null}
          </Line>
        );
      })}
      {s.reasoning ? (
        <p
          data-reasoning
          className="max-w-[75ch] whitespace-pre-wrap break-words text-sm text-muted-foreground"
        >
          {s.reasoning}
        </p>
      ) : null}
      {tools.length > 0 ? (
        <ul className="space-y-1">
          {tools.map((t) => (
            <ToolLineView key={t.id} tool={t} />
          ))}
        </ul>
      ) : null}
      {said ? <p className="max-w-[75ch] whitespace-pre-wrap break-words text-sm">{said}</p> : null}
    </li>
  );
}

function ToolLineView({ tool: t }: { tool: ToolLine }) {
  const failed = Boolean(t.error);
  return (
    <li data-tool={t.name} className="flex min-w-0 items-center gap-2 text-xs">
      <span className="font-mono font-medium">{t.name}</span>
      {t.args && t.args !== "{}" ? (
        <span className="min-w-0 truncate rounded-md px-1.5 py-0.5 font-mono text-muted-foreground shadow-[inset_0_0_0_1px_var(--color-rule)]">
          {clip(t.args, ARGS_MAX)}
        </span>
      ) : null}
      <span className="ml-auto flex shrink-0 items-center gap-1 text-muted-foreground tabular-nums">
        {!t.done ? (
          <>
            <Loader2 aria-hidden className="size-3 animate-spin text-running" />
            <span>running</span>
          </>
        ) : failed ? (
          <>
            <X aria-hidden className="size-3 text-failed" />
            <span className="text-failed">failed</span>
          </>
        ) : t.ms !== undefined ? (
          duration(t.ms)
        ) : null}
      </span>
    </li>
  );
}

function Handed({
  child,
  conversation: c,
  sessionId,
  now,
}: {
  child: RunTurn;
  conversation: Conversation;
  sessionId: string;
  now: number;
}) {
  const w = worked(c, child, now);
  return (
    <li
      data-handed={child.agent}
      className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs"
    >
      <Users aria-hidden className="size-3.5 shrink-0 text-muted-foreground" />
      <span className="text-muted-foreground">Handed to</span>
      <span className="text-sm font-medium">{child.agent}</span>
      {c.backgroundRuns[child.id] ? <InBackground /> : null}
      <StatusPill status={child.status} word={runStatusWord(child.status, child.waiting?.reason)} />
      {w.ms !== null && child.status !== "running" ? (
        <span className="text-muted-foreground tabular-nums">{duration(w.ms)}</span>
      ) : null}
      <Link
        to="/ui/sessions/$sessionId"
        params={{ sessionId }}
        search={{ tab: "runs", run: child.id }}
        className="inline-flex items-center gap-1 rounded text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-ring"
      >
        Open its run
        <ChevronRight aria-hidden className="size-3" />
      </Link>
    </li>
  );
}

function Line({ icon, children }: { icon: ReactNode; children: ReactNode }) {
  return (
    <p className="flex min-w-0 items-start gap-1.5 text-xs text-muted-foreground">
      <span className="mt-px shrink-0">{icon}</span>
      <span className="min-w-0 break-words">{children}</span>
    </p>
  );
}

/** Whether the answer reached the person on the channel; nothing for a run that answers none. */
function ReplyStatus({ run }: { run: Run }) {
  const line = replyLine(run.reply);
  if (!line) return null;
  const Icon = line.tone === "sent" ? Check : line.tone === "failed" ? X : Clock;
  return (
    <p
      data-reply-status={line.tone}
      className={cn(
        "flex items-start gap-1.5 text-xs",
        line.tone === "failed" ? "text-failed" : "text-muted-foreground",
      )}
    >
      <Icon aria-hidden className="mt-px size-3.5 shrink-0" />
      <span>
        {line.text}
        {line.when ? (
          <>
            {line.when.lead}
            <time dateTime={line.when.iso}>{absoluteTime(line.when.iso)}</time>
          </>
        ) : null}
      </span>
    </p>
  );
}

function clip(s: string, max: number): string {
  const one = s.replace(/\s+/g, " ").trim();
  return one.length > max ? `${one.slice(0, max - 1)}…` : one;
}

/** Where a question stands, in the words the person acts on. */
function questionState(status: Question["status"]): string {
  switch (status) {
    case "pending":
      return "Your next message answers this.";
    case "answered":
      return "Answered.";
    case "expired":
      return "Nobody answered in time.";
    case "cancelled":
      return "No longer asked: the run ended.";
    default: {
      const unknown: never = status;
      return `No longer asked (${unknown}).`;
    }
  }
}

/**
 * When the run a waiting message is left for reads it: one waiting for its
 * delegates is woken by it, one held up on a person reads it when it
 * resumes, and one at work when its current step ends.
 */
function readsWhen(run: RunTurn): string {
  if (run.status !== "waiting") return "when its current step ends";
  return wokenByMessage(run.waiting?.reason) ? "now" : "when it resumes";
}
