/**
 * What a waiting run waits for, in the words every part of the dashboard
 * says it in: the trace, the conversation, a run's status beside its name.
 */
import type { Run, RunWaitingFor } from "@/api/types";

const REASONS: readonly RunWaitingFor[] = ["approval", "question", "sandbox", "delegates"];

/** A wait's reason as the brain sent it, typed; null for none, or one this dashboard does not know. */
export function waitReason(raw: unknown): RunWaitingFor | null {
  return REASONS.find((r) => r === raw) ?? null;
}

/**
 * What a run waits for, to follow "Waiting for ". `person` is a wait a
 * person answers, worded for where it is read ("your answer", "a person's
 * approval"); a reason this dashboard does not know is a person's, as every
 * wait once was.
 */
export function waitingOn(reason: RunWaitingFor | null | undefined, person: string): string {
  switch (reason) {
    case "delegates":
      return "its delegates in the background";
    case "sandbox":
      return "room in the sandbox";
    case "approval":
    case "question":
    case null:
    case undefined:
      return person;
    default: {
      const unknown: never = reason;
      return unknown;
    }
  }
}

/**
 * A run's status as a word beside its name: a wait no person answers says
 * what it waits for, so it is not read as one that needs the reader.
 */
export function statusWord(run: Pick<Run, "status" | "waiting_for">): string {
  if (run.status !== "waiting") return run.status;
  switch (run.waiting_for) {
    case "delegates":
      return "waiting for delegates";
    case "sandbox":
      return "waiting for the sandbox";
    default:
      return "waiting";
  }
}
