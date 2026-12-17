/**
 * What a waiting run waits for, in the words every part of the dashboard
 * says it in: the trace, the conversation, a run's status beside its name.
 */
import type { RunWaitingFor } from "@/api/types";

const WAITING = "waiting";

/**
 * Each reason, once: what follows "Waiting for " for a wait no person
 * answers (null for one a person does, worded where it is read), the status
 * word beside a run's name, and whether a message left for the run wakes it
 * at once. A new reason does not compile until it is here.
 */
const WAITS: Record<RunWaitingFor, { on: string | null; word: string; woken: boolean }> = {
  approval: { on: null, word: WAITING, woken: false },
  question: { on: null, word: WAITING, woken: false },
  sandbox: { on: "room in the sandbox", word: "waiting for the sandbox", woken: false },
  delegates: {
    on: "its delegates in the background",
    word: "waiting for delegates",
    woken: true,
  },
};

/** A wait's reason as the brain sent it, typed; null for none, or one this dashboard does not know. */
export function waitReason(raw: unknown): RunWaitingFor | null {
  return typeof raw === "string" && Object.hasOwn(WAITS, raw) ? (raw as RunWaitingFor) : null;
}

/**
 * What a run waits for, to follow "Waiting for ". `person` is a wait a
 * person answers, worded for where it is read ("your answer", "a person's
 * approval"); a reason this dashboard does not know is a person's, as every
 * wait once was.
 */
export function waitingOn(reason: RunWaitingFor | null | undefined, person: string): string {
  const known = waitReason(reason);
  return (known && WAITS[known].on) ?? person;
}

/**
 * A run's status as a word beside its name: a wait no person answers says
 * what it waits for, so it is not read as one that needs the reader.
 */
export function runStatusWord(status: string, reason: unknown): string {
  if (status !== WAITING) return status;
  const known = waitReason(reason);
  return known ? WAITS[known].word : WAITING;
}

/**
 * Whether a message left for a run waiting on `reason` wakes it at once: one
 * waiting on its delegates does, one held up on a person or the sandbox reads
 * it only when it resumes.
 */
export function wokenByMessage(reason: unknown): boolean {
  const known = waitReason(reason);
  return known !== null && WAITS[known].woken;
}
