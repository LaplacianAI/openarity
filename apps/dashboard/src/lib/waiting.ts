/**
 * What a waiting run waits for, in the words every part of the dashboard
 * says it in: the trace, the conversation, a run's status beside its name.
 */
import type { Run, RunWaitingFor } from "@/api/types";

/**
 * Each reason, once: what follows "Waiting for " for a wait no person
 * answers (null for one a person does, worded where it is read), and the
 * status word beside a run's name. A new reason does not compile until it is
 * here.
 */
const WAITS: Record<RunWaitingFor, { on: string | null; word: string }> = {
  approval: { on: null, word: "waiting" },
  question: { on: null, word: "waiting" },
  sandbox: { on: "room in the sandbox", word: "waiting for the sandbox" },
  delegates: { on: "its delegates in the background", word: "waiting for delegates" },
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
export function runStatusWord(run: Pick<Run, "status" | "waiting_for">): string {
  if (run.status !== "waiting") return run.status;
  const known = waitReason(run.waiting_for);
  return known ? WAITS[known].word : "waiting";
}
