/**
 * A session's stream folded into the conversation it shows: what people said,
 * and what each run thought, did and answered, in the brain's own order.
 *
 * Pure, and idempotent on a frame already seen, so a stream followed again
 * after a drop never shows anything twice.
 */
import type {
  AppCSP,
  ApprovalClass,
  ApprovalScope,
  ApprovalStatus,
  CallToolResult,
  RunWaitingFor,
  SessionChoice,
  SessionEnvelope,
  SessionEvent,
  SessionEventFile,
} from "@/api/types";
import { type HandedPost, handedPost, handsOver } from "@/lib/handovers";
import { isRecord } from "@/lib/json";
import { waitReason } from "@/lib/waiting";

export type RunState = "running" | "waiting" | "succeeded" | "failed" | "cancelled";

/** A request the stream showed: what a run asked a person, and how it was answered. */
export type Request = {
  id: string;
  runId: string;
  toolCallId: string;
  tool: string;
  class: ApprovalClass;
  summary: string;
  code: string;
  expiresAt: string;
  status: ApprovalStatus;
  /** A user id; absent while pending, and for one the brain answered. */
  by: string | null;
  via: string | null;
  scope: ApprovalScope | null;
  /** Set aside because the person wrote again instead of answering. */
  superseded: boolean;
};

/** Something a person said. */
export type Said = {
  id: string;
  userId: string;
  text: string;
  /** The files sent with it, in the order they were sent. */
  files: SessionEventFile[];
  at: string;
  /** Waiting for a run to take it. */
  pending: boolean;
  /** The run that took it. */
  readBy: string | null;
  /** The surface it answered by choosing, and the values chosen; null for words typed. */
  choice: SessionChoice | null;
};

/** One tool call, and what it returned once it has. */
export type ToolLine = {
  id: string;
  name: string;
  args: string;
  done: boolean;
  result?: string;
  error?: string;
  ms?: number;
};

/** One model call of a run: what it thought, said and called. */
export type Step = {
  step: number;
  reasoning: string;
  text: string;
  tools: ToolLine[];
  /** Messages a person sent while the run worked, which it read before this step. */
  read: string[];
};

export type RunTurn = {
  id: string;
  agent: string;
  parent: string | null;
  status: RunState;
  startedAt: string;
  endedAt: string | null;
  steps: Step[];
  /** Runs this one handed work to. */
  children: string[];
  output: string;
  error: string;
  /**
   * What it waits for, and what it told the person; null unless it is
   * waiting. A reason this dashboard does not know is null, read as a person's.
   */
  waiting: { reason: RunWaitingFor | null; said: string } | null;
  /** The requests it made, in order. */
  requests: string[];
  /** The files it handed the person, in the order sent, each once. */
  files: SentFile[];
  /** What it told the person while it worked, in the order said, each once. */
  told: Told[];
  /** What its replies handed to other agents, or only mentioned, each reply once. */
  handed: HandedPost[];
  /** What it asked the person and waits on, in the order asked, each once. */
  questions: Question[];
  /** What it showed the person beyond words, in the order shown, each once. */
  shown: Shown[];
  /** The tools with a screen of their own (MCP Apps) it called, in the order called, each once. */
  apps: ShownApp[];
};

/** A run's call to a tool with a screen of its own: the page a client frames, and what it is handed. */
export type ShownApp = {
  runId: string;
  toolCallId: string;
  agent: string;
  /** `<run id>:<seq>`: what its page is fetched and its server's tools called by. */
  ref: string;
  server: string;
  tool: string;
  /** The page's SHA-256. */
  page: string;
  csp: AppCSP | null;
  input: Record<string, unknown> | null;
  result: CallToolResult | null;
  at: string;
};

/** A tool an app called for the conversation's person, and how it went. */
export type AppCalled = {
  tool: string;
  by: string;
  status: "done" | "failed";
  at: string;
  seq: number;
};

/** A surface a run showed: the stored A2UI message, and the name a choice answers it by. */
export type Shown = {
  runId: string;
  toolCallId: string;
  agent: string;
  /** `<run id>:<seq>`; null where the brain takes no answer to it. */
  surface: string | null;
  spec: unknown;
  at: string;
};

/** How a surface was answered: the first message that chose in it. */
export type Chosen = { messageId: string; userId: string; values: string[]; at: string };

/** A question a run asked the person, and how far it has got. */
export type Question = {
  runId: string;
  questionId: string;
  agent: string;
  question: string;
  at: string;
  status: "pending" | "answered" | "expired" | "cancelled";
};

/** Something a run told the person while it worked, by the call that said it. */
export type Told = { runId: string; toolCallId: string; agent: string; text: string; at: string };

/** A file a run handed the person, by the call that sent it. */
export type SentFile = { toolCallId: string; file: SessionEventFile; caption: string };

export type Entry = { kind: "said"; id: string } | { kind: "run"; id: string };

export type Conversation = {
  /** The last frame folded in: where a stream followed again resumes. */
  seen: number | null;
  said: Record<string, Said>;
  runs: Record<string, RunTurn>;
  /** Every request shown, by id. */
  requests: Record<string, Request>;
  /** Each surface answered by choosing, by its ref: the first answer, which the brain keeps. */
  choices: Record<string, Chosen>;
  /** What each app called, by its ref, oldest first. */
  appCalls: Record<string, AppCalled[]>;
  /** Oldest first. A run handed work by another is in its parent, not here. */
  order: Entry[];
  /**
   * The runs started in the background, by id: their parent's delegated
   * frame says so, usually before the run's own start.
   */
  backgroundRuns: Record<string, true>;
};

export const empty: Conversation = {
  seen: null,
  said: {},
  runs: {},
  requests: {},
  choices: {},
  appCalls: {},
  order: [],
  backgroundRuns: {},
};

export function fold(c: Conversation, env: SessionEnvelope): Conversation {
  if (c.seen !== null && env.seq <= c.seen) return c;
  const next = { ...c, seen: env.seq };
  switch (env.kind) {
    case "message": {
      const d = env.data;
      const text = d.parts
        .filter((p) => p.type === "text")
        .map((p) => p.text ?? "")
        .join("");
      const known = c.said[d.id];
      const ref = d.choice?.surface;
      const choices =
        d.choice && ref && !c.choices[ref]
          ? {
              ...c.choices,
              [ref]: { messageId: d.id, userId: d.user_id, values: d.choice.values, at: d.at },
            }
          : c.choices;
      return {
        ...next,
        choices,
        said: {
          ...c.said,
          [d.id]: {
            id: d.id,
            userId: d.user_id,
            text,
            files: d.parts.flatMap((p) => (p.type === "file" && p.file ? [p.file] : [])),
            at: d.at,
            pending: d.state === "pending",
            readBy: known?.readBy ?? null,
            choice: d.choice ?? null,
          },
        },
        order: known ? c.order : [...c.order, { kind: "said", id: d.id }],
      };
    }
    case "message_consumed": {
      const d = env.data;
      const said = { ...c.said };
      for (const id of d.message_ids) {
        const m = said[id];
        if (m) said[id] = { ...m, pending: false, readBy: d.run_id };
      }
      const run = c.runs[d.run_id];
      // The message that started a run is taken before its first step, and is
      // already the turn above it; only one sent while it worked is news.
      const runs =
        run && run.steps.length > 0
          ? {
              ...c.runs,
              [run.id]: onLast(run, (s) => ({ ...s, read: [...s.read, ...d.message_ids] })),
            }
          : c.runs;
      return { ...next, said, runs };
    }
    case "run_started": {
      const d = env.data;
      if (c.runs[d.run_id]) return next;
      const parent = d.parent_run_id ? c.runs[d.parent_run_id] : undefined;
      const run: RunTurn = {
        id: d.run_id,
        agent: d.agent,
        parent: d.parent_run_id ?? null,
        status: "running",
        startedAt: d.at,
        endedAt: null,
        steps: [],
        children: [],
        output: "",
        error: "",
        waiting: null,
        requests: [],
        files: [],
        told: [],
        handed: [],
        questions: [],
        shown: [],
        apps: [],
      };
      const runs = { ...c.runs, [run.id]: run };
      if (parent) {
        runs[parent.id] = { ...parent, children: [...parent.children, run.id] };
        return { ...next, runs };
      }
      // A parent the stream never showed: the child stands on its own.
      return { ...next, runs, order: [...c.order, { kind: "run", id: run.id }] };
    }
    case "step_started": {
      const d = env.data;
      return withRun(next, d.run_id, (r) =>
        resumed(
          r.steps.some((s) => s.step === d.step)
            ? r
            : { ...r, steps: [...r.steps, newStep(d.step)] },
        ),
      );
    }
    case "text_message_chunk":
    case "reasoning_message_chunk": {
      const d = env.data;
      const part = env.kind === "text_message_chunk" ? "text" : "reasoning";
      return withRun(next, d.run_id, (r) =>
        onStep(resumed(r), stepOf(d.message_id), (s) => ({ ...s, [part]: s[part] + d.delta })),
      );
    }
    case "tool_call_chunk": {
      const d = env.data;
      return withRun(next, d.run_id, (r) =>
        onLast(r, (s) => ({
          ...s,
          tools: [...s.tools, { id: d.tool_call_id, name: d.name, args: d.arguments, done: false }],
        })),
      );
    }
    case "tool_call_result": {
      const d = env.data;
      return withRun(next, d.run_id, (r) => ({
        ...resumed(r),
        steps: r.steps.map((s) => ({
          ...s,
          tools: s.tools.map((t) =>
            t.id === d.tool_call_id
              ? {
                  ...t,
                  done: true,
                  result: d.content,
                  ms: d.duration_ms,
                  ...(d.error ? { error: d.error } : {}),
                }
              : t,
          ),
        })),
      }));
    }
    case "approval_requested": {
      const d = env.data;
      if (c.requests[d.approval_id]) return next;
      const request: Request = {
        id: d.approval_id,
        runId: d.run_id,
        toolCallId: d.tool_call_id,
        tool: d.tool,
        class: d.class,
        summary: d.summary,
        code: d.code,
        expiresAt: d.expires_at,
        status: "pending",
        by: null,
        via: null,
        scope: null,
        superseded: false,
      };
      return withRun(
        { ...next, requests: { ...c.requests, [request.id]: request } },
        d.run_id,
        (r) => ({
          ...r,
          requests: [...r.requests, request.id],
        }),
      );
    }
    case "approval_decided": {
      const d = env.data;
      const known = c.requests[d.approval_id];
      if (!known) return next;
      return {
        ...next,
        requests: {
          ...c.requests,
          [known.id]: {
            ...known,
            status: d.decision,
            by: d.by ?? null,
            via: d.via ?? null,
            scope: d.scope ?? null,
            superseded: d.superseded === true,
          },
        },
      };
    }
    case "run_waiting": {
      const d = env.data;
      return withRun(next, d.run_id, (r) => ({
        ...r,
        status: "waiting",
        waiting: { reason: waitReason(d.reason), said: d.said ?? "" },
      }));
    }
    case "file_sent": {
      const d = env.data;
      return withRun(next, d.run_id, (r) =>
        r.files.some((f) => f.toolCallId === d.tool_call_id)
          ? r
          : {
              ...r,
              files: [
                ...r.files,
                { toolCallId: d.tool_call_id, file: d.file, caption: d.caption ?? "" },
              ],
            },
      );
    }
    case "said": {
      const d = env.data;
      return withRun(next, d.run_id, (r) =>
        r.told.some((t) => t.toolCallId === d.tool_call_id)
          ? r
          : {
              ...r,
              told: [
                ...r.told,
                {
                  runId: d.run_id,
                  toolCallId: d.tool_call_id,
                  agent: d.agent,
                  text: d.text,
                  at: d.at,
                },
              ],
            },
      );
    }
    case "ui": {
      const d = env.data;
      return withRun(next, d.run_id, (r) =>
        r.shown.some((x) => x.toolCallId === d.tool_call_id)
          ? r
          : {
              ...r,
              shown: [
                ...r.shown,
                {
                  runId: d.run_id,
                  toolCallId: d.tool_call_id,
                  agent: d.agent,
                  surface: d.surface ?? null,
                  spec: d.spec,
                  at: d.at,
                },
              ],
            },
      );
    }
    case "app": {
      const d = env.data;
      return withRun(next, d.run_id, (r) =>
        r.apps.some((x) => x.ref === d.app) ? r : { ...r, apps: [...r.apps, toShownApp(d)] },
      );
    }
    case "app_called": {
      // The person's call, not a run's: it may come after its run ended, or
      // name no run at all, so it is kept by its app.
      const d = env.data;
      const calls = c.appCalls[d.app] ?? [];
      return {
        ...next,
        appCalls: {
          ...c.appCalls,
          [d.app]: [...calls, { tool: d.tool, by: d.by, status: d.status, at: d.at, seq: env.seq }],
        },
      };
    }
    case "asked": {
      const d = env.data;
      return withRun(next, d.run_id, (r) =>
        r.questions.some((q) => q.questionId === d.question_id)
          ? r
          : {
              ...r,
              questions: [
                ...r.questions,
                {
                  runId: d.run_id,
                  questionId: d.question_id,
                  agent: d.agent,
                  question: d.question,
                  at: d.at,
                  status: "pending",
                },
              ],
            },
      );
    }
    case "answered": {
      const d = env.data;
      return withRun(next, d.run_id, (r) => ({
        ...r,
        questions: r.questions.map((q) =>
          q.questionId === d.question_id ? { ...q, status: d.status } : q,
        ),
      }));
    }
    case "run_finished": {
      const d = env.data;
      return withRun(next, d.run_id, (r) => ({
        ...r,
        waiting: null,
        status: d.status,
        endedAt: d.at,
        output: d.output ?? "",
        error: d.error ?? "",
      }));
    }
    case "other": {
      const post = handedFrame(env.name, env.data);
      if (post) return withRun(next, post.runId, (r) => ({ ...r, handed: withPost(r, post.post) }));
      const started = backgroundRun(env.name, env.data);
      return started && !c.backgroundRuns[started]
        ? { ...next, backgroundRuns: { ...c.backgroundRuns, [started]: true } }
        : next;
    }
  }
}

/**
 * The run a frame says was started in the background: a custom `delegated`
 * frame with `background: true`, which the brain writes on the parent as it
 * starts the delegate. Null for any other frame.
 */
function backgroundRun(kind: string, data: unknown): string | null {
  if (kind !== "custom" || !isRecord(data) || data.name !== "delegated") return null;
  const v = data.value;
  return isRecord(v) && v.background === true && typeof v.run_id === "string" && v.run_id !== ""
    ? v.run_id
    : null;
}

/** A custom `handed` frame: the run whose reply named other agents, and what became of each. */
function handedFrame(kind: string, data: unknown): { runId: string; post: HandedPost } | null {
  if (kind !== "custom" || !isRecord(data) || data.name !== "handed") return null;
  const post = handedPost(data.value);
  return post && typeof data.run_id === "string" ? { runId: data.run_id, post } : null;
}

/**
 * A run's posts with one more. A reply written again after a restart is told
 * again, so its newest word stands. An older brain's names no reply: it is the
 * last's, beside whatever that one holds, as two of them may land there.
 */
function withPost(r: RunTurn, post: HandedPost): HandedPost[] {
  const toolCallId = post.toolCallId ?? r.told.at(-1)?.toolCallId ?? null;
  const held = post.toolCallId ? undefined : r.handed.find((h) => h.toolCallId === toolCallId);
  const kept = (held?.names ?? []).filter(
    (h) => !post.names.some((n) => n.to === h.to && n.handoverId === h.handoverId),
  );
  const p = { toolCallId, names: [...kept, ...post.names] };
  return [...r.handed.filter((h) => h.toolCallId !== p.toolCallId), p];
}

/**
 * What changes when a hand-over may have moved: each hand-over made, and how
 * each top-level run stands. Empty while nothing was handed over, when there
 * are no chains to read.
 */
export function handoverSignal(c: Conversation): string {
  const runs = Object.values(c.runs);
  if (!runs.some((r) => r.handed.some(handsOver))) return "";
  return runs
    .filter((r) => !r.parent)
    .map((r) => `${r.id}:${r.status}:${r.handed.length}`)
    .join(" ");
}

/** A run that carries on after being answered is running again. */
function resumed(r: RunTurn): RunTurn {
  return r.status === "waiting" ? { ...r, status: "running", waiting: null } : r;
}

function newStep(step: number): Step {
  return { step, reasoning: "", text: "", tools: [], read: [] };
}

/** A tool's own screen as a run's turn shows it, from its event. */
function toShownApp(d: Extract<SessionEvent, { kind: "app" }>["data"]): ShownApp {
  return {
    runId: d.run_id,
    toolCallId: d.tool_call_id,
    agent: d.agent,
    ref: d.app,
    server: d.server,
    tool: d.tool,
    page: d.page,
    csp: d.csp ?? null,
    input: d.input ?? null,
    result: d.result ?? null,
    at: d.at,
  };
}

function withRun(c: Conversation, id: string, f: (r: RunTurn) => RunTurn): Conversation {
  const r = c.runs[id];
  return r ? { ...c, runs: { ...c.runs, [id]: f(r) } } : c;
}

/** The step a message id names: `<run_id>:<step>:<part>`, or null for one with none. */
export function stepOf(messageId: string | undefined): number | null {
  const n = Number(messageId?.split(":").at(-2));
  return messageId && Number.isInteger(n) && n > 0 ? n : null;
}

/** Applies f to the named step, made if it is new, or to the last one for none. */
function onStep(r: RunTurn, step: number | null, f: (s: Step) => Step): RunTurn {
  if (step === null) return onLast(r, f);
  const at = r.steps.findIndex((s) => s.step === step);
  if (at === -1) return { ...r, steps: [...r.steps, f(newStep(step))] };
  return { ...r, steps: r.steps.map((s, i) => (i === at ? f(s) : s)) };
}

/** Applies f to the run's last step, making a first one if it has none. */
function onLast(r: RunTurn, f: (s: Step) => Step): RunTurn {
  const last = r.steps.at(-1);
  if (!last) return { ...r, steps: [f(newStep(1))] };
  return { ...r, steps: [...r.steps.slice(0, -1), f(last)] };
}

/** What a run spent its working on, for the line its working folds to. */
export type Worked = {
  steps: number;
  tools: number;
  handed: string[];
  read: number;
  ms: number | null;
};

export function worked(c: Conversation, r: RunTurn, now: number): Worked {
  const end = r.endedAt ? Date.parse(r.endedAt) : now;
  const ms = end - Date.parse(r.startedAt);
  return {
    steps: r.steps.length,
    tools: r.steps.reduce((n, s) => n + s.tools.length, 0),
    handed: r.children.map((id) => c.runs[id]?.agent ?? "").filter((a) => a !== ""),
    read: r.steps.reduce((n, s) => n + s.read.length, 0),
    ms: Number.isFinite(ms) && ms >= 0 ? ms : null,
  };
}

/** What a run has said so far: the last step's text, the one being written. */
export function saying(r: RunTurn): string {
  for (let i = r.steps.length - 1; i >= 0; i--) {
    const text = r.steps[i]?.text ?? "";
    if (text !== "") return text;
  }
  return "";
}

/**
 * What a run and the runs it handed work to told the person while they
 * worked, oldest first: a delegate speaks into the conversation it works for.
 */
export function toldIn(c: Conversation, run: RunTurn): Told[] {
  return inTree(c, run, (r) => r.told);
}

/**
 * What a run and the runs it handed work to showed the person, oldest first:
 * a delegate shows through the conversation it works for.
 */
export function shownIn(c: Conversation, run: RunTurn): Shown[] {
  return inTree(c, run, (r) => r.shown);
}

/**
 * The tools with a screen of their own that a run and the runs it handed
 * work to called, oldest first.
 */
export function appsIn(c: Conversation, run: RunTurn): ShownApp[] {
  return inTree(c, run, (r) => r.apps);
}

/** What a run and the runs it handed work to hold, by f, oldest first. */
function inTree<T extends { at: string }>(
  c: Conversation,
  run: RunTurn,
  f: (r: RunTurn) => T[],
): T[] {
  const all: T[] = [];
  const seen = new Set<string>();
  const walk = (r: RunTurn) => {
    if (seen.has(r.id)) return;
    seen.add(r.id);
    all.push(...f(r));
    for (const id of r.children) {
      const child = c.runs[id];
      if (child) walk(child);
    }
  };
  walk(run);
  // Stable: what happened in the same instant keeps the order it was walked in.
  return all.sort(byTime);
}

/**
 * What a run and the runs it handed work to asked the person, oldest first:
 * a delegate asks through the conversation it works for.
 */
export function questionsIn(c: Conversation, run: RunTurn): Question[] {
  return inTree(c, run, (r) => r.questions);
}

/**
 * The run a message sent now is left for, as the brain picks it: the
 * conversation's newest top-level run that is running or waiting
 * (ActiveSessionRun in runs.sql), then down its tree while a run has exactly
 * one running child (SteerTree): delegates running side by side leave it with
 * their parent, which reads it once they have all reported. A delegate in the
 * background is counted but never one to read it: its parent reads it now, as
 * one parked for it is woken by it. None when no top-level run is at work. A
 * message is handed up when its run ends unread, so this names the run that
 * reads it until then.
 *
 * Worked out here, as a steer is not linked to its message, so it can differ
 * from the brain's:
 * - for a message left before the tree below it changed;
 * - for a run whose parent the stream never showed, taken as top-level here;
 * - for a queued top-level run, which the brain counts and the stream never shows;
 * - for a message sent through POST /runs, left for its agent's run
 *   (ActiveAgentRun), not the conversation's newest;
 * - by the stream's start times standing for the brain's creation times.
 */
export function readerOf(c: Conversation): RunTurn | undefined {
  let active: RunTurn | undefined;
  for (const run of Object.values(c.runs)) {
    const atWork = run.status === "running" || run.status === "waiting";
    if (atWork && isTopLevel(c, run) && (!active || later(run, active))) active = run;
  }
  // Down from a top-level run, which has no shown parent: a cycle in the
  // parents never reaches here.
  let reader = active;
  while (reader) {
    const parentId = reader.id;
    const running = Object.values(c.runs).filter(
      (r) => r.parent === parentId && r.status === "running",
    );
    // Counted as the brain counts, background or not; never walked into one.
    if (running.length !== 1 || (running[0] && c.backgroundRuns[running[0].id])) break;
    reader = running[0];
  }
  return reader;
}

/** Whether a started after b: newer, then the greater id, the brain's order. */
function later(a: RunTurn, b: RunTurn): boolean {
  const newer = compareTimes(a.startedAt, b.startedAt);
  return newer > 0 || (newer === 0 && a.id > b.id);
}

/** Whether a run is top-level: its parent, if any, the stream never showed. */
function isTopLevel(c: Conversation, run: RunTurn): boolean {
  return !run.parent || !c.runs[run.parent];
}

/**
 * Whether no run of the conversation is at work or waiting on a person: what
 * it showed asks nobody now.
 */
export function atRest(c: Conversation): boolean {
  // Top-level as readerOf has it: a run whose parent the stream never showed counts.
  return !Object.values(c.runs).some(
    (r) => isTopLevel(c, r) && (r.status === "running" || r.status === "waiting"),
  );
}

/**
 * A stream time as milliseconds, 0 when it does not read. Never compare the
 * strings: the brain trims a fraction's trailing zeros, so "…:05Z" sorts
 * after "…:05.5Z" as text though it came first.
 */
export function atMs(at: string): number {
  const t = Date.parse(at);
  return Number.isNaN(t) ? 0 : t;
}

/**
 * Which of two times is first: negative when a is. A millisecond first, then
 * what the brain sends below one (it writes microseconds), so two in the same
 * millisecond still keep their order. Not as text: the brain trims a
 * fraction's trailing zeros, so "…05Z" sorts after "…05.5Z" as text.
 */
export function compareTimes(a: string, b: string): number {
  const x = belowMs(a);
  const y = belowMs(b);
  return atMs(a) - atMs(b) || (x < y ? -1 : x > y ? 1 : 0);
}

/** The digits of a fraction past the millisecond, padded so equal times compare equal as text. */
function belowMs(at: string): string {
  const fraction = /\.(\d+)/.exec(at)?.[1] ?? "";
  return fraction.slice(3).padEnd(6, "0");
}

/** Oldest first, by when each happened. */
export const byTime = (a: { at: string }, b: { at: string }): number => compareTimes(a.at, b.at);
