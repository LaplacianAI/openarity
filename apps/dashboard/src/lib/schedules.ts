/**
 * What a schedule or a watcher is doing, said for a person: its state, why
 * it paused, what each fire or check did, and the one line its page opens
 * with. Every word here is shown; none names a field or a code.
 */
import type {
  PausedReason,
  Schedule,
  ScheduledNewsItem,
  ScheduleFire,
  SchedulePlace,
  ScheduleStatus,
  ScheduleTarget,
  Watcher,
  WatcherStatus,
} from "@/api/types";
import { lengthSays, timeBoth } from "@/lib/when";

/** A status as `StatusPill` draws it: its word, which also picks its look. */
export function statusWord(status: string): string {
  return status === "waiting_secret" ? "needs its secret" : status;
}

/** Why one paused, in a sentence. */
export function pausedSays(
  reason: PausedReason | string | undefined,
  failing = "5 failed runs in a row",
): string {
  switch (reason) {
    case "by_person":
      return "Paused by a person.";
    case "failing":
      return `Paused after ${failing}.`;
    case "maker_cannot_run":
      return "Paused: its maker may no longer run it, or post where it answers.";
    case "maker_gone":
      return "Paused: its maker left the team.";
    case "no_agent":
      return "Paused: it has no agent to run it.";
    case "found":
      return "Paused: it found what it was looking for. Resume it to have it look again.";
    case "device_gone":
      return "Paused: the device it runs on was signed out. Delete it, and ask your agent for another on one that is linked.";
    default:
      return "Paused.";
  }
}

/**
 * What one fire or check did. `look` is the status word `StatusPill` draws,
 * so a skipped or missed fire reads as something that did not happen, a
 * failure as a failure, and the quiet outcomes stay quiet.
 */
export type Outcome = { look: string; says: string };

const FIRES: Record<string, Outcome> = {
  started: { look: "running", says: "Started" },
  late: { look: "waiting", says: "Started late" },
  catch_up: { look: "waiting", says: "Ran once for the times it missed" },
  missed: { look: "missed", says: "Missed: the brain was down; one catch-up ran for it" },
  skipped_busy: { look: "skipped", says: "Skipped: its conversation was busy" },
  skipped_cap: { look: "skipped", says: "Skipped: the team's runs an hour were used" },
  skipped_maker: { look: "skipped", says: "Skipped: its maker may not run it now" },
  skipped_target: { look: "skipped", says: "Skipped: it had no agent to run it" },
  skipped_person: { look: "skipped", says: "Skipped: not wanted that time" },
  silent: { look: "succeeded", says: "Ran, with nothing to say" },
  answered: { look: "answered", says: "Answered" },
  failed: { look: "failed", says: "Failed" },
  cancelled: { look: "cancelled", says: "Cancelled" },
};

const CHECKS: Record<string, Outcome> = {
  unchanged: { look: "unchanged", says: "Unchanged" },
  baseline: { look: "unchanged", says: "First look: kept to compare against" },
  changed: { look: "changed", says: "Changed: a run started" },
  held: { look: "waiting", says: "Changed, held for its cooldown" },
  error: { look: "failed", says: "Could not read it" },
  delivered: { look: "changed", says: "Called: a run started" },
  duplicate: { look: "unchanged", says: "Called again with the same delivery" },
  skipped_cap: { look: "skipped", says: "Skipped: the team's runs an hour were used" },
  skipped_maker: { look: "skipped", says: "Skipped: its maker may not run it now" },
};

/**
 * Whether where it answers is a chat, whose conversation its runs share. A
 * channel's top level may have one or not, by its platform: a page that shows
 * one asks its conversation (useInChat); a list says no more than this.
 */
export function answersInChat(t: Pick<ScheduleTarget, "kind">): boolean {
  return t.kind === "chat" || t.kind === "direct" || t.kind === "device";
}

const CHAT_BUSY: Outcome = { look: "skipped", says: "Skipped: the chat stayed busy" };

const DEVICE_OFF: Outcome = { look: "missed", says: "Missed: its device was asleep or off" };

/**
 * `inChat` is whether its runs are in a chat, which is then what was busy, and `onDevice` whether
 * a device begins it, which is then what was off.
 */
export function fireSays(outcome: string, inChat = false, onDevice = false): Outcome {
  if (inChat && outcome === "skipped_busy") return CHAT_BUSY;
  if (onDevice && outcome === "missed") return DEVICE_OFF;
  return FIRES[outcome] ?? { look: outcome, says: outcome.replaceAll("_", " ") };
}

export function checkSays(outcome: string): Outcome {
  return CHECKS[outcome] ?? FIRES[outcome] ?? { look: outcome, says: outcome.replaceAll("_", " ") };
}

/** Under this it is the wait for the next tick, not a run that was late. */
const LATE_FROM_MS = 2 * 60_000;

/** How late a fire's run started, when that is worth saying; one that never ran was not late. */
export function lateSays(f: ScheduleFire): string {
  const late = Date.parse(f.fired_at) - Date.parse(f.scheduled_for);
  if (!f.run_id || late < LATE_FROM_MS) return "";
  return `, ${Math.round(late / 60_000)} min after it was due`;
}

/**
 * A news item's outcome, whichever kind made it. It does not say where it runs, so one that was
 * missed names neither the brain nor a device.
 */
export function newsSays(item: ScheduledNewsItem): Outcome {
  if (item.schedule_id && item.outcome === "missed")
    return { look: "missed", says: "Missed: what begins it was off" };
  return item.watcher_id ? checkSays(item.outcome) : fireSays(item.outcome);
}

/** Why the agent that is to answer cannot do so in a place. */
export function placeReason(p: SchedulePlace, agent: string): string | null {
  if (p.available) return null;
  switch (p.reason) {
    case "needs_channel_write":
      return "Posting at a channel's top level needs channel:write";
    case "not_in_channel":
      return `${agent}'s bot is not in it: invite it first`;
    case "agent_no_bot":
      return `${agent} has no bot on ${p.channel.name}: give it one there first`;
    case "agent_not_in_chat":
      return `${agent}'s bot is not known to be in it: invite it and mention it there once`;
    case "agent_not_in_direct":
      return `These direct messages are with another bot: message ${agent}'s bot and choose those instead`;
    default:
      return "Not available";
  }
}

/** One that a person's device looks for by itself: nobody can have it look from here. */
export function looksOnDevice(w: Pick<Watcher, "source">): boolean {
  return w.source === "window" || w.source === "folder";
}

/** What a watcher looks at, and how often. */
export function watchesSays(
  w: Pick<Watcher, "source" | "url" | "every_seconds"> & Partial<Pick<Watcher, "place" | "target">>,
): string {
  if (w.source === "webhook") return "its address is called";
  const here = w.source === "window" ? "the window of" : "the folder";
  const what = looksOnDevice(w) ? here : w.source === "feed" ? "the feed" : "the page";
  const at = looksOnDevice(w)
    ? ` ${w.place ?? ""} on ${w.target?.label ?? "a device"}`
    : w.url
      ? ` ${w.url.replace(/^https?:\/\//, "")}`
      : "";
  const every = w.every_seconds ? `, every ${lengthSays(w.every_seconds)}` : "";
  return `${what}${at}${every}`;
}

/**
 * Whose yes an agent's proposal or ask waits for: the reader's, its maker's,
 * or, while who the reader is is not known, a yes.
 */
function yes(mine: boolean | null): { whose: string; until: string } {
  if (mine === null) return { whose: "a yes", until: "it is confirmed" };
  return mine
    ? { whose: "your yes", until: "you confirm" }
    : { whose: "its maker's yes", until: "its maker confirms" };
}

/** It has no agent, and would still start if it had one. */
export function needsAgent(x: Pick<Schedule | Watcher, "agent_id" | "status">): boolean {
  return !x.agent_id && x.status !== "done" && x.status !== "deleted";
}

/**
 * Whether resuming one could start it: not once its maker left, or may no
 * longer run it or post where it answers, which is refused whoever asks.
 */
export function canResume(x: Pick<Schedule | Watcher, "maker_cannot_resume">): boolean {
  return x.maker_cannot_resume !== true;
}

/**
 * What one paused opens with when its maker cannot start it again, whatever
 * paused it: what is left to do comes first, as anything else would not start
 * it. Its maker is told what they lack; others, whether an admin can help. One
 * that answers its maker alone is not handed on.
 */
function lostSays(x: Schedule | Watcher, mine: boolean | null, failing?: string): string | null {
  if (canResume(x)) return null;
  const agent = needsAgent(x);
  const resume = `${agent ? "choose its agent and " : ""}resume it`;
  if (mine) {
    const or = x.can_take_over ? "or an admin can take it over" : "or delete it";
    return `Paused: you may no longer run it, or post where it answers. Once you may again, ${resume}, ${or}.`;
  }
  const why = x.paused_reason;
  const said =
    why === "maker_gone" || why === "maker_cannot_run"
      ? pausedSays(why)
      : `${pausedSays(agent ? "no_agent" : why, failing)} Its maker left, or may no longer run it or post where it answers.`;
  if (x.can_take_over)
    return `${said} An admin can take it over${agent ? " and choose its agent" : ""}.`;
  return x.created_by
    ? `${said} It answers them alone, so only they can ${resume}, once they may again. Or delete it and make another.`
    : `${said} It answered them alone: delete it and make another.`;
}

/**
 * What one with no agent opens with, before anything else it might say: it
 * starts nothing until it has one, which its maker alone may choose.
 */
function noAgentSays(x: Schedule | Watcher, mine: boolean | null): string | null {
  if (!needsAgent(x)) return null;
  const paused = x.status === "paused";
  const says = paused ? pausedSays("no_agent") : "It has no agent to run it.";
  if (mine === null) return says;
  if (!mine) return `${says} Its maker can choose one.`;
  if (!paused) return `${says} Choose one.`;
  return x.paused_reason === "no_agent"
    ? `${says} Choose one to start it again.`
    : `${says} Choose one, then resume it.`;
}

/**
 * The one line a schedule's page opens with: what is next, or what needs the
 * reader. `mine` is whether the reader made it; only its maker can confirm.
 */
export function scheduleFinding(
  s: Schedule,
  mine: boolean | null = true,
  reader?: string,
): string | null {
  const y = yes(mine);
  const before = lostSays(s, mine) ?? noAgentSays(s, mine);
  if (before) return before;
  if (s.status === "proposed") return `Waiting for ${y.whose}: an agent proposed it.`;
  if (s.waiting_change)
    return `An agent asked ${s.waiting_change.says}. It runs as it is until ${y.until}.`;
  if (s.status === "paused") return pausedSays(s.paused_reason);
  if (s.status === "done") return "It fired once, as it was set to, and will not fire again.";
  const [first, second] = s.upcoming;
  if (!first) return null;
  const a = timeBoth(first, s.timezone, reader).here;
  return second
    ? `Next fires ${a}, then ${timeBoth(second, s.timezone, reader).here}.`
    : `Next fires ${a}.`;
}

/** What paused a watcher that kept failing. */
const WATCHER_FAILING = "5 failed runs in a row, or a day of failing to read";

/** The same for a watcher. */
export function watcherFinding(w: Watcher, mine: boolean | null = true): string | null {
  const y = yes(mine);
  const before = lostSays(w, mine, WATCHER_FAILING) ?? noAgentSays(w, mine);
  if (before) return before;
  if (w.status === "proposed") return `Waiting for ${y.whose}: an agent proposed it.`;
  if (w.status === "waiting_secret") {
    if (mine === null) return "It starts once it has a secret.";
    return mine
      ? "It starts once it has a secret: generate one, and give it to the sender."
      : "It starts once its maker generates its secret.";
  }
  if (w.waiting_change)
    return `An agent asked ${w.waiting_change.says}. It runs as it is until ${y.until}.`;
  if (w.status === "paused") return pausedSays(w.paused_reason, WATCHER_FAILING);
  return null;
}

/** What the lists show: every state but a deleted one. */
export const SCHEDULE_STATUSES: ScheduleStatus[] = ["proposed", "active", "paused", "done"];
export const WATCHER_STATUSES: WatcherStatus[] = ["proposed", "waiting_secret", "active", "paused"];
