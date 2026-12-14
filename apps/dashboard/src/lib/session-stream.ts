/**
 * A session's stream folded into the conversation it shows: what people said,
 * and what each run thought, did and answered, in the brain's own order.
 *
 * Pure, and idempotent on a frame already seen, so a stream followed again
 * after a drop never shows anything twice.
 */
import type {
  ApprovalClass,
  ApprovalScope,
  ApprovalStatus,
  SessionChoice,
  SessionEnvelope,
  SessionEventFile,
} from "@/api/types";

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
  /** Why it stopped for a person, and what it told them; null unless it is waiting. */
  waiting: { reason: string; said: string } | null;
  /** The requests it made, in order. */
  requests: string[];
  /** The files it handed the person, in the order sent, each once. */
  files: SentFile[];
  /** What it told the person while it worked, in the order said, each once. */
  told: Told[];
  /** What it asked the person and waits on, in the order asked, each once. */
  questions: Question[];
  /** What it showed the person beyond words, in the order shown, each once. */
  shown: Shown[];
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
  /** Oldest first. A run handed work by another is in its parent, not here. */
  order: Entry[];
};

export const empty: Conversation = {
  seen: null,
  said: {},
  runs: {},
  requests: {},
  choices: {},
  order: [],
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
        questions: [],
        shown: [],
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
        waiting: { reason: d.reason, said: d.said ?? "" },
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
    case "other":
      return next;
  }
}

/** A run that carries on after being answered is running again. */
function resumed(r: RunTurn): RunTurn {
  return r.status === "waiting" ? { ...r, status: "running", waiting: null } : r;
}

function newStep(step: number): Step {
  return { step, reasoning: "", text: "", tools: [], read: [] };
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

/** How far up a run's parents readerOf looks, so a cycle in bad data ends. */
const MAX_RUN_DEPTH = 64;

/**
 * The run a message sent now is left for, as the brain picks it: the
 * conversation's newest top-level run that is running or waiting
 * (ActiveSessionRun in runs.sql), then in its tree the deepest running run,
 * the newest, the greatest id (SteerTree), else that top-level run itself;
 * none when no top-level run is at work. A message is handed up when its run
 * ends unread, so this names the run that reads it until then. Worked out
 * here, as a steer is not linked to its message: it can differ from the
 * brain's for a message left for one delegate before a deeper one started,
 * for a run whose parent the stream never showed (taken as top-level here),
 * and by the stream's start times standing for the brain's creation times.
 */
export function readerOf(c: Conversation): RunTurn | undefined {
  const placed = Object.values(c.runs).map((run) => ({ run, ...topOf(c, run) }));
  // Newer, then the greater id: the brain's order after depth.
  const later = (a: RunTurn, b: RunTurn): boolean => {
    const newer = compareTimes(a.startedAt, b.startedAt);
    return newer > 0 || (newer === 0 && a.id > b.id);
  };
  let active: RunTurn | undefined;
  for (const { run, depth } of placed) {
    const atWork = run.status === "running" || run.status === "waiting";
    if (depth === 0 && atWork && (!active || later(run, active))) active = run;
  }
  let reader: (typeof placed)[number] | undefined;
  for (const p of placed) {
    if (p.top !== active || p.run.status !== "running") continue;
    if (
      !reader ||
      p.depth > reader.depth ||
      (p.depth === reader.depth && later(p.run, reader.run))
    ) {
      reader = p;
    }
  }
  return reader?.run ?? active;
}

/**
 * A run's top-level run and its depth under it, up the parents the stream
 * showed: a run whose parent was never shown is top-level, and a cycle stops
 * at MAX_RUN_DEPTH.
 */
function topOf(c: Conversation, run: RunTurn): { top: RunTurn; depth: number } {
  let top = run;
  let depth = 0;
  for (let up = run.parent ? c.runs[run.parent] : undefined; up && depth < MAX_RUN_DEPTH; depth++) {
    top = up;
    up = up.parent ? c.runs[up.parent] : undefined;
  }
  return { top, depth };
}

/** Whether no run of the conversation is at work or waiting on a person: what it showed asks nobody now. */
export function atRest(c: Conversation): boolean {
  // Top-level as readerOf has it: a run whose parent the stream never showed counts.
  return !Object.values(c.runs).some(
    (r) => topOf(c, r).depth === 0 && (r.status === "running" || r.status === "waiting"),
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
