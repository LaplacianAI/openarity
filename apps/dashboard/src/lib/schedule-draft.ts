/**
 * A schedule or watcher form, as typed, and the request it makes — or the
 * sentence that says why it makes none. The brain checks every field again;
 * these are so a mistake is said beside the field, before anything is sent.
 */
import type {
  CreateScheduleRequest,
  CreateWatcherRequest,
  Schedule,
  ScheduleTargetPick,
  ScheduleWhen,
  UpdateScheduleRequest,
  UpdateWatcherRequest,
  Watcher,
  WatcherSource,
} from "@/api/types";
import { canResume, looksOnDevice } from "@/lib/schedules";
import { instantToWall, knownZone, wallToInstant } from "@/lib/when";

/** What a form with no agent is told, beside the field and in the bar. */
export const NEEDS_AGENT = "Choose the agent that runs it.";

/** What is still wrong with a form: a missing agent is answered by choosing one. */
export function stillWrong(problem: string | null, agent: AgentPick): string | null {
  return problem === NEEDS_AGENT && agent ? null : problem;
}

/** The brain's own caps. */
export const MAX_NAME = 80;
export const MAX_OBJECTIVE = 4000;
const MIN_EVERY = 60;
const MAX_EVERY = 31 * 86_400;
const MAX_COOLDOWN = 7 * 86_400;

export type Unit = "s" | "m" | "h" | "d" | "w";
const UNIT_SECONDS: Record<Unit, number> = { s: 1, m: 60, h: 3_600, d: 86_400, w: 604_800 };

export type WhenMode = "once" | "repeat" | "cron";

/** The agent that runs it, or null until one is chosen: each needs one. */
export type AgentPick = { id: string; name: string } | null;

export type ScheduleDraft = {
  name: string;
  objective: string;
  mode: WhenMode;
  /** Once: a wall date and time, read in `zone`. */
  date: string;
  time: string;
  /** Repeat: every `every` `unit`s. */
  every: string;
  unit: Unit;
  cron: string;
  zone: string;
  agent: AgentPick;
  /** Null is its own conversation, the brain's default. */
  target: ScheduleTargetPick | null;
  targetLabel: string;
};

export function emptyScheduleDraft(zone: string): ScheduleDraft {
  return {
    name: "",
    objective: "",
    mode: "cron",
    date: "",
    time: "09:00",
    every: "1",
    unit: "h",
    cron: "0 9 * * 1-5",
    zone,
    agent: null,
    target: null,
    targetLabel: "",
  };
}

/** A length a person typed: its seconds, or the sentence that says why it is not one. */
export type Length = { seconds: number } | { error: string };

/** The range a length must fall in, with each end as a person reads it; a floor above 0 says its own. */
type Range = { max: number; most: string } & ({ min: 0 } | { min: number; least: string });

const EVERY: Range = { min: MIN_EVERY, least: "a minute", max: MAX_EVERY, most: "31 days" };
/** A person's own device looks: its battery is what that costs, and no server's time. */
const DEVICE_EVERY: Range = { ...EVERY, min: 10, least: "10 seconds" };
const DEVICE_COOLDOWN: Range = { min: 60, least: "a minute", max: MAX_COOLDOWN, most: "7 days" };
const COOLDOWN: Range = { min: 0, max: MAX_COOLDOWN, most: "7 days" };

/** Seconds for "every N unit", or why not. */
export function lengthOf(n: string, unit: Unit, what: string, range: Range): Length {
  const t = n.trim();
  if (!/^\d+$/.test(t)) return { error: `Say ${what} as a whole number.` };
  const seconds = Number(t) * UNIT_SECONDS[unit];
  if (seconds < range.min && "least" in range)
    return { error: `${cap(what)} is at least ${range.least}.` };
  if (seconds > range.max) return { error: `${cap(what)} is at most ${range.most}.` };
  return { seconds };
}

function cap(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/** The rule the draft's When says, or why it says none. */
export function whenOf(d: ScheduleDraft): ScheduleWhen | string {
  // Every rule is read in its zone, so one the browser does not know is said here, not by the brain.
  if (!knownZone(d.zone)) return "Pick a time zone from the list, such as Europe/London.";
  return ruleOf(d);
}

/** The rule as written, its zone not checked: a once alone needs the browser to read it. */
function ruleOf(d: ScheduleDraft): ScheduleWhen | string {
  switch (d.mode) {
    case "cron": {
      const rule = d.cron.trim();
      if (!rule) return "Write a cron rule, or pick one.";
      return { kind: "cron", cron: rule };
    }
    case "repeat": {
      const l = lengthOf(d.every, d.unit, "how often", EVERY);
      return "error" in l ? l.error : { kind: "every", every_seconds: l.seconds };
    }
    case "once": {
      if (!d.date || !d.time) return "Say the day and the time it runs.";
      const at = wallToInstant(d.date, d.time, d.zone);
      if (!at) return `${d.date} ${d.time} does not happen in ${d.zone}: the clocks skip it.`;
      return { kind: "at", at };
    }
  }
}

function nameAndObjective(
  name: string,
  objective: string,
): { name: string; objective: string } | string {
  const n = name.trim();
  const o = objective.trim();
  if (!n) return "Name it.";
  if ([...n].length > MAX_NAME) return `A name is ${MAX_NAME} characters at most.`;
  if (!o) return "Say what each run is to do.";
  if ([...o].length > MAX_OBJECTIVE)
    return `The objective is ${[...o].length} characters; ${MAX_OBJECTIVE} at most.`;
  return { name: n, objective: o };
}

export function scheduleRequest(d: ScheduleDraft): CreateScheduleRequest | string {
  const base = nameAndObjective(d.name, d.objective);
  if (typeof base === "string") return base;
  const when = whenOf(d);
  if (typeof when === "string") return when;
  if (!d.agent) return NEEDS_AGENT;
  return {
    ...base,
    when,
    timezone: d.zone,
    agent_id: d.agent.id,
    ...(d.target ? { target: d.target } : {}),
  };
}

/** The agent one runs, as a form holds it. */
function agentOf(x: Pick<Schedule | Watcher, "agent_id" | "agent_name">): AgentPick {
  return x.agent_id ? { id: x.agent_id, name: x.agent_name ?? x.agent_id } : null;
}

/**
 * What an edit says of the agent, or null while none is chosen. One paused for
 * want of one is started again by being given one: that is why it is edited.
 */
function agentChange(
  x: Pick<Schedule | Watcher, "agent_id" | "status" | "paused_reason" | "maker_cannot_resume">,
  agent: AgentPick,
): { agent_id?: string; status?: "active" } | null {
  if (!agent) return null;
  if (agent.id === x.agent_id) return {};
  return { agent_id: agent.id, ...(resumesWithAgent(x) ? { status: "active" } : {}) };
}

/**
 * Paused for want of an agent: choosing one is what starts it again. One
 * paused for anything else stays so, as whoever or whatever paused it meant, and
 * so does one that cannot be resumed: refused that, it would not keep the agent.
 */
export function resumesWithAgent(
  x: Pick<Schedule | Watcher, "agent_id" | "status" | "paused_reason" | "maker_cannot_resume">,
): boolean {
  return !x.agent_id && x.status === "paused" && x.paused_reason === "no_agent" && canResume(x);
}

/** A schedule's draft, to edit it. Where it answers cannot change, so it is not drafted. */
export function scheduleDraftOf(s: Schedule): ScheduleDraft {
  const d = emptyScheduleDraft(s.timezone);
  d.name = s.name;
  d.objective = s.objective;
  if (s.when.kind === "cron") {
    d.mode = "cron";
    d.cron = s.when.cron ?? "";
  } else if (s.when.kind === "every") {
    d.mode = "repeat";
    const sec = s.when.every_seconds ?? 3600;
    const unit = (["w", "d", "h", "m"] as Unit[]).find((u) => sec % UNIT_SECONDS[u] === 0) ?? "m";
    d.unit = unit;
    d.every = String(sec / UNIT_SECONDS[unit]);
  } else {
    // A once reads back as the day and time it fires, in its own zone.
    d.mode = "once";
    d.cron = "";
    const wall = s.when.at ? instantToWall(s.when.at, s.timezone) : null;
    if (wall) [d.date, d.time] = [wall.date, wall.time];
  }
  d.agent = agentOf(s);
  return d;
}

/** Only what changed, as the brain's PATCH takes it; a string says why not. */
export function scheduleUpdate(s: Schedule, d: ScheduleDraft): UpdateScheduleRequest | string {
  const base = nameAndObjective(d.name, d.objective);
  if (typeof base === "string") return base;
  const out: UpdateScheduleRequest = {};
  if (base.name !== s.name) out.name = base.name;
  if (base.objective !== s.objective) out.objective = base.objective;
  if (d.zone !== s.timezone) out.timezone = d.zone;
  // A zone the brain already holds needs no check, though this browser may not know
  // it, unless a once must be read in it.
  const when = d.zone === s.timezone && d.mode !== "once" ? ruleOf(d) : whenOf(d);
  if (typeof when === "string") return when;
  // A once whose day and time read as they did is unchanged, even in the hour
  // the clocks pass twice, where the instant it was saved at may be the second.
  const wall = s.when.kind === "at" && s.when.at ? instantToWall(s.when.at, d.zone) : null;
  const same = d.mode === "once" && wall !== null && wall.date === d.date && wall.time === d.time;
  if (!same && JSON.stringify(when) !== JSON.stringify(s.when)) out.when = when;
  const agent = agentChange(s, d.agent);
  return agent ? { ...out, ...agent } : NEEDS_AGENT;
}

export type WatcherDraft = {
  name: string;
  objective: string;
  source: WatcherSource;
  url: string;
  selector: string;
  /** Empty is the team's shortest. */
  every: string;
  everyUnit: Unit;
  /** Empty is the brain's hour; 0 holds nothing. */
  cooldown: string;
  cooldownUnit: Unit;
  agent: AgentPick;
  target: ScheduleTargetPick | null;
  targetLabel: string;
};

export function emptyWatcherDraft(): WatcherDraft {
  return {
    name: "",
    objective: "",
    source: "web_page",
    url: "",
    selector: "",
    every: "",
    everyUnit: "h",
    cooldown: "",
    cooldownUnit: "h",
    agent: null,
    target: null,
    targetLabel: "",
  };
}

function urlOf(v: string): string | null {
  const t = v.trim();
  try {
    const u = new URL(t);
    return u.protocol === "https:" || u.protocol === "http:" ? t : null;
  } catch {
    return null;
  }
}

function lengths(d: WatcherDraft): { every_seconds?: number; cooldown_seconds?: number } | string {
  const out: { every_seconds?: number; cooldown_seconds?: number } = {};
  const there = looksOnDevice(d);
  if (d.source !== "webhook" && d.every.trim()) {
    const l = lengthOf(d.every, d.everyUnit, "how often it looks", there ? DEVICE_EVERY : EVERY);
    if ("error" in l) return l.error;
    out.every_seconds = l.seconds;
  }
  if (d.cooldown.trim()) {
    const l = lengthOf(
      d.cooldown,
      d.cooldownUnit,
      "the cooldown",
      there ? DEVICE_COOLDOWN : COOLDOWN,
    );
    if ("error" in l) return l.error;
    out.cooldown_seconds = l.seconds;
  }
  return out;
}

export function watcherRequest(d: WatcherDraft): CreateWatcherRequest | string {
  const base = nameAndObjective(d.name, d.objective);
  if (typeof base === "string") return base;
  const out: Omit<CreateWatcherRequest, "agent_id"> = { ...base, source: d.source };
  if (d.source !== "webhook") {
    const url = urlOf(d.url);
    if (!url)
      return `Give the address of the ${d.source === "feed" ? "feed" : "page"}, starting https:// or http://.`;
    out.url = url;
  }
  if (d.source === "web_page" && d.selector.trim()) out.selector = d.selector.trim();
  const l = lengths(d);
  if (typeof l === "string") return l;
  Object.assign(out, l);
  if (d.target) out.target = d.target;
  return d.agent ? { ...out, agent_id: d.agent.id } : NEEDS_AGENT;
}

export function watcherDraftOf(w: Watcher): WatcherDraft {
  const d = emptyWatcherDraft();
  d.name = w.name;
  d.objective = w.objective;
  d.source = w.source;
  d.url = w.url ?? "";
  d.selector = w.selector ?? "";
  const split = (sec: number): [string, Unit] => {
    const unit = (["w", "d", "h", "m"] as Unit[]).find((u) => sec % UNIT_SECONDS[u] === 0) ?? "s";
    return [String(sec / UNIT_SECONDS[unit]), unit];
  };
  if (w.every_seconds) [d.every, d.everyUnit] = split(w.every_seconds);
  if (w.cooldown_seconds === 0) [d.cooldown, d.cooldownUnit] = ["0", "h"];
  else [d.cooldown, d.cooldownUnit] = split(w.cooldown_seconds);
  d.agent = agentOf(w);
  return d;
}

/** Only what changed. What it watches and where it answers cannot change. */
export function watcherUpdate(w: Watcher, d: WatcherDraft): UpdateWatcherRequest | string {
  const base = nameAndObjective(d.name, d.objective);
  if (typeof base === "string") return base;
  const l = lengths(d);
  if (typeof l === "string") return l;
  const out: UpdateWatcherRequest = {};
  if (base.name !== w.name) out.name = base.name;
  if (base.objective !== w.objective) out.objective = base.objective;
  if (w.source === "web_page" && d.selector.trim() !== (w.selector ?? ""))
    out.selector = d.selector.trim();
  if (l.every_seconds !== undefined && l.every_seconds !== w.every_seconds)
    out.every_seconds = l.every_seconds;
  if (l.cooldown_seconds !== undefined && l.cooldown_seconds !== w.cooldown_seconds)
    out.cooldown_seconds = l.cooldown_seconds;
  const agent = agentChange(w, d.agent);
  return agent ? { ...out, ...agent } : NEEDS_AGENT;
}
