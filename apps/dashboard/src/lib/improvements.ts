import type {
  Improvement,
  ImprovementChange,
  ImprovementConversation,
  ImprovementFilter,
  ImprovementKind,
  ImprovementMark,
  ImprovementMemory,
  ImprovementReplay,
  ImprovementReplayOutcome,
  ImprovementReplayRun,
  ImprovementWatch,
  ImproverPass,
} from "@/api/types";
import { waitedFor } from "@/lib/format";
import { count } from "@/lib/runs";

/** The permission that decides a proposal, over and above the write it makes. */
export const APPROVE = "improvement:approve";

export const KIND_WORDS: Record<ImprovementKind, string> = {
  instructions: "Instructions",
  description: "Description",
  skill_grant: "Skill added",
  skill_drop: "Skill removed",
  skill_new: "New skill",
  skill_edit: "Skill edit",
  server_grant: "Server access",
  server_drop: "Server removed",
  tools_narrow: "Tool limits",
  builtin_tool: "Built-in tools",
  tool_note: "Tool note",
  limits: "Limits",
  delegation: "Delegation",
  pattern: "Loop",
  memory_new: "New memory",
  memory_edit: "Memory edit",
  memory_drop: "Memory dropped",
};

export const MARK_WORDS: Record<ImprovementMark, string> = {
  widens_access: "widens access",
  widens_reach: "widens reach",
  raises_cost: "raises cost",
  changes_code: "changes code",
  changes_discovery: "changes how it is found",
  changes_behaviour: "changes how it works",
};

/** "Instructions", or a kind this build does not know, as the brain named it. */
export function kindWords(kind: string): string {
  return KIND_WORDS[kind as ImprovementKind] ?? kind.replace(/_/g, " ");
}

/** "general" or "domain"; nothing for a memory proposal, which has no scope of weakness. */
export function scopeWords(scope: Improvement["scope"]): string {
  if (scope === null) return "";
  return scope === "invariant" ? "general" : "domain";
}

const MEMORY_KINDS = ["memory_new", "memory_edit", "memory_drop"] as const;
export type MemoryKind = (typeof MEMORY_KINDS)[number];

export function isMemoryKind(kind: string): kind is MemoryKind {
  return (MEMORY_KINDS as readonly string[]).includes(kind);
}

const OWNER_WORDS: Record<ImprovementMemory["scope"], string> = {
  team: "The team's memory",
  agent: "An agent's memory",
  conversation: "A conversation's memory",
};

/** Whose the proposal is: the agent it changes, or whose memory it becomes. */
export function ownerWords(item: Pick<Improvement, "agent" | "memory">): string {
  if (item.agent) return item.agent.name;
  return item.memory ? OWNER_WORDS[item.memory.scope] : "";
}

/** A change of one text or one value, as a memory proposal's changes are. */
type Single = ImprovementChange & {
  type: "text" | "value";
  before: string | null;
  after: string | null;
};

function single(
  changes: ImprovementChange[],
  field: string,
  type: Single["type"],
): Single | undefined {
  return changes.find((c): c is Single => c.field === field && c.type === type);
}

/** What a memory proposal's expectation always is; another one is the proposer's own, and shown. */
export const MEMORY_EXPECTS = "Runs that reach this memory know it without being told again.";

/** One fact a memory proposal shows, under its label. */
export type FactRow = { label: string; text: string; muted: boolean };

/**
 * The facts a memory proposal shows, in reading order: what a new one
 * remembers, the fact an edit replaces above the one it becomes, or what a
 * drop forgets. The brain sends a text change only when the wording differs,
 * so an edit of how a memory is used alone shows its unchanged wording.
 */
export function memoryFacts(item: Pick<Improvement, "kind" | "memory" | "changes">): FactRow[] {
  const text = single(item.changes, "text", "text");
  const wording = item.memory?.text ?? null;
  const row = (label: string, t: string | null | undefined, muted = false): FactRow[] =>
    t === null || t === undefined ? [] : [{ label, text: t, muted }];
  switch (item.kind) {
    case "memory_edit":
      return text?.before != null && text.after != null
        ? [...row("Now", text.before, true), ...row("Becomes", text.after)]
        : row("Keeps the wording", wording);
    case "memory_drop":
      return row("Forgets", text?.before ?? wording, true);
    case "memory_new":
      return row("Remembers", text?.after ?? wording);
    default:
      // Not a memory kind: there is no fact to show.
      return [];
  }
}

/** How a memory reaches its owner's runs. */
export function usedWords(always: boolean): string {
  return always ? "In every prompt" : "Found by search";
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/**
 * A memory's last day, "2026-12-12", as "12 Dec 2026". The brain keeps a
 * day with no zone, so it is read as written, never through a Date; one it
 * cannot read is shown as it came.
 */
export function dayWords(day: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day);
  const month = m ? MONTHS[Number(m[2]) - 1] : undefined;
  return m && month ? `${Number(m[3])} ${month} ${m[1]}` : day;
}

/** One fact about how a memory is used: its value, and what it was when an edit changes it. */
export type MemoryUse = { label: string; value: string; was?: string };

/** How a memory's always reads in a change, as the brain writes it. */
const ALWAYS_ON = "on";
/** A last day of none, as the brain writes it in a change. */
const NO_DAY = "none";
const NO_LAST_DAY = "no last day";

function lastDay(day: string | null | undefined): string {
  return day && day !== NO_DAY ? dayWords(day) : NO_LAST_DAY;
}

/**
 * How the memory a proposal makes is used: in every prompt or found by
 * search, and its last day if it has one. An edit that changes either says
 * what it was. A dropped memory is going, so nothing is said of its use.
 */
export function memoryUse(item: Pick<Improvement, "kind" | "memory" | "changes">): MemoryUse[] {
  const m = item.memory;
  if (item.kind === "memory_drop" || !m) return [];
  const edit = item.kind === "memory_edit";
  const always = edit ? single(item.changes, "always", "value") : undefined;
  const until = edit ? single(item.changes, "valid_until", "value") : undefined;
  const out: MemoryUse[] = [
    {
      label: "Used",
      value: usedWords(m.always),
      ...(always ? { was: usedWords(always.before === ALWAYS_ON) } : {}),
    },
  ];
  if (m.valid_until || until) {
    out.push({
      label: "Holds until",
      value: lastDay(m.valid_until),
      ...(until ? { was: lastDay(until.before) } : {}),
    });
  }
  return out;
}

const CONVERSATION_WORDS: Record<string, string> = {
  direct: "a direct conversation",
  group: "a group conversation",
  thread: "a thread",
};

/** A conversation, by its kind and its channel: "a group conversation on ops-slack". */
export function conversationWords(c: ImprovementConversation): string {
  const kind = CONVERSATION_WORDS[c.kind] ?? "a conversation";
  return c.channel ? `${kind} on ${c.channel}` : kind;
}

/**
 * How a memory with no speaker to name says where it came from: a
 * conversation's own memory belongs to it; any other was asked in it.
 */
export function askedLead(memory: Improvement["memory"]): string {
  return memory?.scope === "conversation" ? "Belongs to" : "Asked in";
}

/** The speaker, while they have a name to show; a blank one says nothing. */
export function speakerOf(item: Pick<Improvement, "speaker">): Improvement["speaker"] {
  return item.speaker?.name?.trim() ? item.speaker : null;
}

/**
 * What deciding a proposal needs, beyond improvement:approve: what making
 * the change by hand needs. A memory's is memory:write, with agent:write for
 * an agent's; a conversation's is shown only to who may read every one.
 */
export function writesNeeded(item: Pick<Improvement, "kind" | "agent">): string[] {
  if (isMemoryKind(item.kind))
    return item.agent ? ["memory:write", "agent:write"] : ["memory:write"];
  if (item.kind === "skill_edit") return ["skill:write"];
  if (item.kind === "skill_new") return ["agent:write", "skill:write"];
  return ["agent:write"];
}

/** The write permissions the proposal needs that the caller does not hold. */
export function missingWrites(
  item: Pick<Improvement, "kind" | "agent">,
  can: (p: string) => boolean,
): string[] {
  return writesNeeded(item).filter((p) => !can(p));
}

/** Whether a changed field is a skill's script, which is shown in full and never folded. */
export function isScript(field: string): boolean {
  return field.startsWith("files/scripts/");
}

/** A name in a list change: kept, or taken away, or added. */
export type ListName = { name: string; change: "kept" | "del" | "add" };

/**
 * A list change in reading order: the names as they were, those taken away
 * marked, then the names added. The kept ones give the change its context.
 */
export function listNames(change: ImprovementChange): ListName[] {
  const before = Array.isArray(change.before) ? change.before : [];
  const after = Array.isArray(change.after) ? change.after : [];
  return [
    ...before.map((name): ListName => ({ name, change: after.includes(name) ? "kept" : "del" })),
    ...after.filter((n) => !before.includes(n)).map((name): ListName => ({ name, change: "add" })),
  ];
}

const FIELD_WORDS: Record<string, string> = {
  instructions: "Instructions",
  description: "Description",
  pattern: "Pattern",
  max_tokens: "Max tokens",
  max_steps: "Max steps",
  steer_continuations: "Continuations after a steer",
  token_budget: "Token budget",
  delegation: "Delegation",
  web: "Can search the web and read pages",
  browser: "Can drive a browser",
  workspace: "Can work in a workspace",
  code: "Writes scripts that call its tools",
  skills: "Skills",
  delegates: "Agents it may hand work to",
  mcp_servers: "MCP servers",
  notes: "Tool notes",
  body: "Body",
};

/** A changed field in the words the agent and skill pages use; a skill's file is its path. */
export function fieldWords(field: string): string {
  if (field.startsWith("files/")) return field.slice("files/".length);
  return FIELD_WORDS[field] ?? field.replace(/_/g, " ");
}

/**
 * The tabs: what is waiting, what is in force, what in force its watch
 * flagged, everything that ended without being (or no longer being) in
 * force, and the passes of the improver that wrote them.
 */
export type Tab = "waiting" | "applied" | "flagged" | "closed" | "passes";

/** The tabs that list proposals, each by the statuses it holds. */
export type StatusTab = Exclude<Tab, "passes">;

export const TAB_STATUSES: Record<StatusTab, ImprovementFilter[]> = {
  waiting: ["waiting"],
  applied: ["applied"],
  flagged: ["flagged"],
  closed: ["rejected", "reverted", "withdrawn"],
};

export const TAB_WORDS: Record<Tab, string> = {
  waiting: "Waiting",
  applied: "Applied",
  flagged: "Flagged",
  closed: "Closed",
  passes: "Passes",
};

/**
 * The tabs a caller may open: waiting, the closed group and the passes quote
 * runs only an approver may read; flagged changes are applied ones, which
 * every member sees.
 */
export function tabsFor(canApprove: boolean): Tab[] {
  return canApprove
    ? ["waiting", "applied", "flagged", "closed", "passes"]
    : ["applied", "flagged"];
}

/** The tab asked for if it may be opened, else the first the caller has. */
export function tabOf(asked: Tab | undefined, canApprove: boolean): Tab {
  const tabs = tabsFor(canApprove);
  return asked !== undefined && tabs.includes(asked) ? asked : (tabs[0] as Tab);
}

/** What a pass found, one signature read apart: "tool", "crm__close_ticket", "misused tool". */
export type SignatureWords = { part: string; target: string; cause: string };

/** "tool:crm__close_ticket:misused_tool", or "instructions::skipped_step", in words. */
export function signatureWords(signature: string): SignatureWords {
  // The part and cause come from closed sets with no colon, so a target
  // holding one ("tool:crm:lookup") still reads back whole between them.
  const first = signature.indexOf(":");
  const last = signature.lastIndexOf(":");
  const words = (t: string) => t.replace(/_/g, " ").trim();
  if (first < 0) return { part: words(signature), target: "", cause: "" };
  if (first === last)
    return {
      part: words(signature.slice(0, first)),
      target: "",
      cause: words(signature.slice(first + 1)),
    };
  return {
    part: words(signature.slice(0, first)),
    target: signature.slice(first + 1, last),
    cause: words(signature.slice(last + 1)),
  };
}

/** Whether any pass on the pages read is still running: the list is read again until none is. */
export function anyPassRunning(
  pages: { items: Pick<ImproverPass, "status">[] }[] | undefined,
): boolean {
  return pages?.some((p) => p.items.some((x) => x.status === "running")) ?? false;
}

/** "skill:triage" as "skill triage"; a tool is "server/tool", which stays as it is. */
export function prunedWords(pruned: string): string {
  const at = pruned.indexOf(":");
  return at < 0 ? pruned : `${pruned.slice(0, at)} ${pruned.slice(at + 1)}`;
}

/** What came of a pass, as a sentence: a person is told what it did, not its status. */
export function passOutcome(
  pass: Pick<ImproverPass, "status" | "proposed" | "screened_out" | "error" | "cut_short">,
): string {
  if (pass.status === "running") return "Running…";
  if (pass.status === "failed") return pass.error ? `Failed: ${pass.error}` : "Failed";
  const held =
    pass.screened_out > 0
      ? `${pass.screened_out.toLocaleString("en-US")} held back by the screen`
      : null;
  // Cut short, "nothing to change" would claim a look it never finished.
  let made: string;
  if (pass.cut_short) {
    if (pass.proposed > 0) made = `${count(pass.proposed, "proposal")}, then cut short`;
    // Held back is proposed, then refused: "before it proposed" would be false.
    else if (held) return `Cut short with none kept, ${held}`;
    else made = "Cut short before it proposed anything";
  } else {
    made = pass.proposed > 0 ? count(pass.proposed, "proposal") : "Nothing to change";
  }
  return held ? `${made}, ${held}` : made;
}

/** "2 changes wait for approval; the oldest for 3 days." */
export function waitingFinding(
  items: Pick<Improvement, "created_at">[],
  more: boolean,
  now: number = Date.now(),
): string {
  if (items.length === 0) return "No changes wait for approval.";
  const n = `${count(items.length, "change")}${more ? " or more" : ""}`;
  const verb = items.length === 1 && !more ? "waits" : "wait";
  // Newest first, so the oldest is the last one read; past a page it is unknown.
  const oldest = items.reduce((a, b) =>
    Date.parse(a.created_at) <= Date.parse(b.created_at) ? a : b,
  );
  const tail = more
    ? ""
    : items.length === 1
      ? `, for ${waitedFor(oldest.created_at, now)}`
      : `; the oldest for ${waitedFor(oldest.created_at, now)}`;
  return `${n} ${verb} for approval${tail}.`;
}

/**
 * Why a watch flagged its change, in words. A change that saved nothing is
 * said by what it aimed to save: cheaper, quicker, or both.
 */
export function flagWords(
  flag: ImprovementWatch["flag"],
  saves: Improvement["saves"] = [],
): string {
  if (flag === "worse") return "its runs went worse";
  if (flag === "costlier") return "its runs cost more, with no fewer failures";
  if (flag === "both") return "its runs went worse and cost more";
  if (flag === "no_saving") {
    // Flagged when any one saving it named is missing, so both named reads
    // "both", not as if each failed.
    const cost = saves?.includes("cost");
    const time = saves?.includes("time");
    const aim =
      cost && time
        ? "both cheaper and quicker"
        : cost
          ? "cheaper"
          : time
            ? "quicker"
            : "cheaper or quicker";
    return `its good runs did not get ${aim}, as it expected`;
  }
  return "";
}

/** "Flagged, its runs went worse: 7 of 10 went wrong after, 2 of 10 before." */
export function watchHeadline(w: ImprovementWatch, saves: Improvement["saves"] = []): string {
  const counts = `${w.after.bad} of ${w.after.runs} went wrong after, ${w.before.bad} of ${w.before.runs} before`;
  switch (w.status) {
    case "watching":
      return `Watching: ${w.after.runs} of ${w.needed} runs so far`;
    case "clear":
      return `Clear: ${counts}`;
    case "flagged":
      return `Flagged, ${flagWords(w.flag, saves)}: ${counts}`;
    case "cleared":
      return `Flagged (${flagWords(w.flag, saves)}), then cleared: ${counts}`;
    case "ended":
      return w.ended_why === "reverted"
        ? `Ended when reverted: ${w.after.runs} of ${w.needed} runs counted`
        : `Ended with too few runs: ${w.after.runs} of ${w.needed} in 30 days`;
  }
}

/** The agent's usual rate before the change, and the bar it sets. */
export function usualWords(w: ImprovementWatch): string {
  if (w.bar === null || w.bar === undefined) {
    return `Too little history to judge against: ${count(w.baseline_runs, "run")} before it.`;
  }
  return `Usually ${w.baseline_bad} of ${w.baseline_runs} went wrong; flagged at ${w.bar} of ${w.needed}.`;
}

const tokensNumber = new Intl.NumberFormat("en-US");

/**
 * "Tokens a run 1,000 → 1,200 · steps 4 → 5", or null with nothing counted.
 * An efficiency change is judged on its good runs, so its tokens are said as
 * theirs.
 */
export function costWords(w: ImprovementWatch, goal?: Improvement["goal"]): string | null {
  const n = (v: number | null | undefined) =>
    v === null || v === undefined ? "—" : tokensNumber.format(v);
  if (w.before.tokens == null && w.after.tokens == null) return null;
  const a = goal === "efficiency" ? "a good run" : "a run";
  return `Tokens ${a} ${n(w.before.tokens)} → ${n(w.after.tokens)} · steps ${n(w.before.steps)} → ${n(w.after.steps)}`;
}

/** "41 s", "1 min 5 s", or "—" for none. */
export function workTime(ms: number | null | undefined): string {
  if (ms === null || ms === undefined) return "—";
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s} s`;
  const rest = s % 60;
  return rest === 0 ? `${Math.floor(s / 60)} min` : `${Math.floor(s / 60)} min ${rest} s`;
}

/** "Work time a good run 41 s → 33 s", leaving out waits for a person, or null with neither side counted. */
export function timeWords(w: ImprovementWatch): string | null {
  if (w.before.work_ms == null && w.after.work_ms == null) return null;
  return `Work time a good run ${workTime(w.before.work_ms)} → ${workTime(w.after.work_ms)}`;
}

/** What an efficiency change aims to save, in words: "Saves cost", "Saves time". */
export const SAVES_WORDS: Record<"cost" | "time", string> = {
  cost: "Saves cost",
  time: "Saves time",
};

/** The waste marks and the spread an efficiency pass is started by, in words. */
const REASON_WORDS: Record<string, string> = {
  repeated_call: "the same call made twice",
  retried_error: "a failed call made again",
  unused_tools: "tools offered and left unused",
  near_step_cap: "runs close to their step limit",
  long_tool_wait: "a long wait on a tool",
  spread: "costly runs far above the usual",
};

/** "efficiency:repeated_call:crm__lookup" as its words and tool; null for any other signature. */
export function efficiencyReason(signature: string): { words: string; target: string } | null {
  if (!signature.startsWith("efficiency:")) return null;
  const rest = signature.slice("efficiency:".length);
  const i = rest.indexOf(":");
  const name = i < 0 ? rest : rest.slice(0, i);
  return {
    words: REASON_WORDS[name] ?? name.replace(/_/g, " "),
    target: i < 0 ? "" : rest.slice(i + 1),
  };
}

/** "The pattern it targeted: in 3 of 10 runs before, 0 of 10 after", or null for a removal. */
export function patternWords(w: ImprovementWatch): string | null {
  if (w.before.signature == null || w.after.signature == null) return null;
  return `The pattern it targeted: in ${w.before.signature} of ${w.before.runs} runs before, ${w.after.signature} of ${w.after.runs} after`;
}

/** What a try on a past run came to, beside the run itself, and how it reads. */
export type ReplayOutcome = { words: string; tone: "good" | "bad" | "neutral" };

const OUTCOME_WORDS: Record<ImprovementReplayOutcome, ReplayOutcome & { phrase: string }> = {
  fixed: { words: "Went wrong, now done", tone: "good", phrase: "that went wrong now done" },
  still_bad: {
    words: "Went wrong, still does",
    tone: "neutral",
    phrase: "that went wrong still do",
  },
  kept: { words: "Went well, still does", tone: "neutral", phrase: "that went well still do" },
  broke: { words: "Went well, now goes wrong", tone: "bad", phrase: "that went well now go wrong" },
  unclear: { words: "Could not tell", tone: "neutral", phrase: "could not tell" },
};

export function replayOutcome(r: ImprovementReplayRun): ReplayOutcome {
  if (r.status === "queued" || r.status === "trying")
    return { words: "Still to try", tone: "neutral" };
  if (r.status === "skipped") return { words: "Not tried", tone: "neutral" };
  if (r.status === "failed") return { words: "The try failed", tone: "neutral" };
  const { words, tone } = OUTCOME_WORDS[r.outcome ?? "unclear"];
  return { words, tone };
}

/**
 * How long a change being tried may go with no try moving before the list
 * stops reading it again: longer than one try may take (30 minutes at most).
 */
export const TRYING_QUIET_MS = 45 * 60_000;

/**
 * How long a change whose tries are all still queued, waiting behind other
 * changes' tries, is read again.
 */
export const QUEUED_QUIET_MS = 6 * 60 * 60_000;

/**
 * Whether a change is still being tried and still moving: a try began or
 * ended within TRYING_QUIET_MS of now, or, with none begun yet, it was
 * proposed within QUEUED_QUIET_MS.
 */
export function replayMoving(item: Improvement, now: number): boolean {
  if (item.replay?.status !== "trying") return false;
  let last = Number.NEGATIVE_INFINITY;
  for (const r of item.replay.runs) {
    for (const at of [r.started_at, r.finished_at]) {
      if (at) last = Math.max(last, Date.parse(at));
    }
  }
  if (last === Number.NEGATIVE_INFINITY) return now - Date.parse(item.created_at) < QUEUED_QUIET_MS;
  return now - last < TRYING_QUIET_MS;
}

/** Whether a run that went well goes wrong with the change. */
export function replayWorse(r: ImprovementReplay | null | undefined): boolean {
  return !!r?.runs.some((x) => x.outcome === "broke");
}

/** The tries in one line: "Tried on 4 past runs: 2 that went wrong now done · 2 that went well still do". */
export function replaySummary(r: ImprovementReplay): string {
  const done = r.runs.filter((x) => x.status === "done");
  if (r.status === "off") return "Not tried on past runs: trying was off";
  if (r.status === "trying") {
    const total = r.runs.filter((x) => x.status !== "skipped").length;
    const finished = r.runs.filter((x) => x.status === "done" || x.status === "failed").length;
    return finished > 0
      ? `Trying on past runs… ${finished} of ${total} tried`
      : "Trying on past runs…";
  }
  if (r.status === "none")
    return r.runs.some((x) => x.status === "failed")
      ? "Every try on a past run failed"
      : "Not tried on any past run";
  const tally = new Map<ImprovementReplayOutcome, number>();
  for (const x of done) {
    const o = x.outcome ?? "unclear";
    tally.set(o, (tally.get(o) ?? 0) + 1);
  }
  const order: ImprovementReplayOutcome[] = ["fixed", "still_bad", "kept", "broke", "unclear"];
  const parts = order
    .filter((o) => tally.has(o))
    .map((o) => `${tally.get(o)} ${OUTCOME_WORDS[o].phrase}`);
  return `Tried on ${count(done.length, "past run")}: ${parts.join(" · ")}`;
}

/** "18,400 → 12,000 tokens · 9 → 5 steps · 41 s → 20 s", or null before the try is done. */
export function replayCost(r: ImprovementReplayRun): string | null {
  if (!r.after) return null;
  const n = (v: number) => v.toLocaleString("en-US");
  return `${n(r.before.tokens)} → ${n(r.after.tokens)} tokens · ${r.before.steps} → ${r.after.steps} steps · ${workTime(r.before.work_ms)} → ${workTime(r.after.work_ms)}`;
}

/** What a call in a try was served as. */
export const SERVED_WORDS: Record<"recorded" | "live" | "not_made", string> = {
  recorded: "As in the past run",
  live: "Looked up now",
  not_made: "Skipped",
};
