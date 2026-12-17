/**
 * A tool's own screen (an MCP App) calling its server's tools, made by the
 * dashboard for the conversation's person: asked about first when the brain
 * wants their yes, waited for while it paces the conversation, refused with
 * why otherwise, and stopped with the frame that asked.
 */
import { callSessionApp } from "@/api";
import { ApiError } from "@/api/client";
import type { CallToolResult } from "@/api/types";
import { errorResult } from "@/lib/app-bridge";

/** The person's yes to a first call: this call, or the tool's calls for the rest of the conversation. */
export type Consent = "once" | "conversation";

/** What asking about a call comes back with: a yes, a no, or too many already waiting. */
export type CallAnswer = Consent | "no" | "busy";

/**
 * The most of a call, as JSON, the person is asked about. A call bigger than
 * this cannot be read in a question, so it is not made: a yes to what was
 * not seen is no yes.
 */
export const MOST_ASKED = 100_000;

/** How many times a call the brain is pacing is tried again, and the longest wait between, in seconds. */
export const PACED_TRIES = 8;
export const LONGEST_WAIT = 30;

/**
 * What the brain answers a first call the person has not said yes to: a 409
 * whose body is this, as text (`openapi.yaml`). Any other 409 is a refusal.
 */
export const CONSENT_REQUIRED = "consent_required";

/** Who may call, as it stands now: read again after every wait. */
export type Caller = {
  teamId: string;
  sessionId: string;
  /** The app's ref, its calls are made by. */
  ref: string;
  /** The reader is known and may act through the app. */
  may: boolean;
  /** Why not, for the app: "" while it is not yet known. */
  why: string;
};

export async function callFor(
  now: () => Caller,
  name: string,
  args: Record<string, unknown>,
  {
    ask,
    signal,
    paced,
  }: {
    ask: (tool: string, args: Record<string, unknown>) => Promise<CallAnswer>;
    signal: AbortSignal;
    /**
     * Told when a wait the brain asked for starts, with how the person stops
     * it; what it returns is called when the wait ends.
     */
    paced?: (stop: () => void) => () => void;
  },
): Promise<CallToolResult> {
  const gone = () => errorResult("The app was closed.");
  // The reader may stop being able to act while the person answers, or the
  // brain paces: asked again before every call.
  const refused = () => {
    const c = now();
    return c.may ? null : errorResult(c.why || "The dashboard is still checking who you are.");
  };
  let consent: Consent | undefined;
  for (let tries = 0; ; ) {
    if (signal.aborted) return gone();
    const no = refused();
    if (no) return no;
    const c = now();
    try {
      return await callSessionApp(
        c.teamId,
        c.sessionId,
        c.ref,
        { name, arguments: args, ...(consent ? { consent } : {}) },
        signal,
      );
    } catch (err) {
      if (signal.aborted) return gone();
      if (!(err instanceof ApiError)) return errorResult("The call did not reach openarity.");
      if (err.status === 409 && err.message === CONSENT_REQUIRED) {
        // Asked once a call: a yes the brain still wants again is not asked twice.
        if (consent !== undefined) return errorResult("The call still needs your yes.");
        if ((JSON.stringify(args) ?? "").length > MOST_ASKED) {
          return errorResult("This call is too large to show you, so it was not made.");
        }
        const answer = await ask(name, args);
        if (answer === "busy") return errorResult("Too many questions are waiting. Try again.");
        if (answer === "no") return errorResult("You did not allow this call.");
        consent = answer;
        continue;
      }
      if (err.status === 429 && tries < PACED_TRIES) {
        tries++;
        // Stopped by the person, or with the frame.
        const wait = new AbortController();
        const stopWait = () => wait.abort();
        signal.addEventListener("abort", stopWait);
        const ended = paced?.(stopWait);
        try {
          await pause(Math.min(err.retryAfter ?? 1, LONGEST_WAIT), wait.signal);
        } finally {
          signal.removeEventListener("abort", stopWait);
          ended?.();
        }
        if (signal.aborted) return gone();
        if (wait.signal.aborted) return errorResult("You stopped waiting for this call.");
        continue;
      }
      return errorResult(err.message);
    }
  }
}

/** Waits a number of seconds, or until stopped. */
function pause(seconds: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const t = setTimeout(done, seconds * 1000);
    function done() {
      clearTimeout(t);
      signal.removeEventListener("abort", done);
      resolve();
    }
    signal.addEventListener("abort", done);
  });
}
