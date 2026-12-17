/**
 * Asking the team: what may be sent, and what a refusal means to the person
 * who asked. The brain decides; this only says it in the dashboard's words
 * and catches, before sending, the one rule a person can see coming.
 */
import { ApiError } from "@/api/client";

/**
 * Said on Team settings while the team has no model: its hub, which runs
 * schedules, watchers and API runs that name no agent, runs on it.
 */
export const NO_MODEL = "The hub can't run until a model is set.";

/** The brain's limit on what a run is asked, in bytes of UTF-8. */
export const ASK_LIMIT_BYTES = 100 * 1024;

const encoder = new TextEncoder();

/**
 * What is wrong with a question before it is sent, or null. Blank is not
 * an error to show: the send is just not offered.
 */
export function askProblem(input: string): string | null {
  if (encoder.encode(input).length > ASK_LIMIT_BYTES) {
    return "That is more than 100 KB. Shorten it, or attach the rest to a channel message instead.";
  }
  if (input.includes("\u0000")) {
    return "It holds a character that can't be sent. Paste it again as plain text.";
  }
  return null;
}

/** What starting a run takes in a team. */
export const RUN_WRITE = "run:write";

/** Ctrl+Enter, or ⌘+Enter on a Mac: Enter alone is a new line. */
export function isSend(e: { key: string; metaKey: boolean; ctrlKey: boolean }): boolean {
  return e.key === "Enter" && (e.metaKey || e.ctrlKey);
}

/** What a form says while no agent is chosen for what it starts or connects. */
export function chooseTheAgent(what: "it" | "the channel"): string {
  return `Choose the agent that answers ${what}.`;
}

/**
 * Whether the brain refused an agent the team does not have, or no longer
 * has: a 400 in its words (api.NotTeamsAgent, pinned on the brain's side by
 * TestNotTeamsAgentKeepsTheWordsTheDashboardReads).
 */
export function isNotTeamsAgent(err: unknown): boolean {
  return (
    err instanceof ApiError && err.status === 400 && /not an agent of this team/i.test(err.message)
  );
}

/** Why asking failed, and whether the remedy is on Team settings. */
export type AskRefusal = { text: string; settings: boolean };

/**
 * The brain stored what was asked and started nothing: no run will answer.
 * The words are the brain's reason.
 */
export class Unanswered extends Error {
  constructor(readonly reason: string) {
    super(reason);
    this.name = "Unanswered";
  }
}

/** The builder runs on the team's model, and only on it. */
export const NO_BUILDER_MODEL = "The builder can't run until the team has a model.";

/**
 * Why a message the brain stored gets no answer, in the dashboard's words.
 * The reasons are gateway/answer.go's cannotRun: a team with no model stops
 * only the builder (an agent runs on its own); and a conversation with no
 * agent that answers it, as one started before an agent was required, or
 * whose agent was deleted since.
 */
export function unansweredRefusal(reason: string): AskRefusal {
  if (/no model/i.test(reason)) return { text: NO_BUILDER_MODEL, settings: true };
  if (/no agent answers/i.test(reason)) {
    return {
      text: "No agent answers this conversation. Start a new one and choose who answers it.",
      settings: false,
    };
  }
  if (/may not start runs/i.test(reason)) {
    return { text: "You can't start runs in this team. An admin can grant it.", settings: false };
  }
  return { text: `No run will answer it: ${reason}.`, settings: false };
}

export function askRefusal(err: unknown): AskRefusal {
  if (err instanceof Unanswered) return unansweredRefusal(err.reason);
  if (err instanceof ApiError) {
    if (err.status === 403) {
      return { text: "You can't start runs in this team. An admin can grant it.", settings: false };
    }
    if (isNotTeamsAgent(err)) {
      return { text: "That agent is no longer in this team. Choose another.", settings: false };
    }
    if ((err.status === 400 || err.status === 409) && err.message) {
      // The brain names the rule in a sentence of its own.
      return { text: `The brain refused it: ${err.message}.`, settings: false };
    }
    if (err.status < 500) return { text: "The brain refused it.", settings: false };
  }
  return {
    text: "Couldn't reach the brain, so nothing was asked. Try again.",
    settings: false,
  };
}

/**
 * Why a tap on a surface was not sent, in the dashboard's words: a reason
 * the brain gave as it refused it, or the error the send failed with.
 */
export function choiceRefusal(why: { reason: string } | { error: unknown }): string {
  if ("reason" in why) {
    const r = why.reason;
    // The brain's words for a tap it refused: notShown and notOffered in
    // apps/brain/internal/gateway/choice.go. Each side has a test holding
    // the words, so a change to one fails until the other follows.
    if (/nothing shown/i.test(r))
      return "Your choice was not sent: this conversation no longer shows that question.";
    if (/does not offer/i.test(r))
      return "Your choice was not sent: the question does not offer that.";
    return `Your choice was not sent. ${unansweredRefusal(r).text}`;
  }
  const err = why.error;
  if (err instanceof ApiError) {
    // What the brain's conversation route answers a write it refuses.
    if (err.unauthenticated) return "Your choice was not sent: sign in again, then tap it again.";
    if (err.status === 403) {
      return "Your choice was not sent: only the person this conversation is with answers it, with run:write.";
    }
    // A channel's conversation, or a schedule's or a watcher's, which nobody writes in.
    if (err.status === 409) {
      return "Your choice was not sent: this conversation can't be answered from the dashboard.";
    }
    if (err.status < 500) return `Your choice was not sent. ${askRefusal(err).text}`;
  }
  // It may have been stored before the answer was lost. The key is one a
  // surface, so a second tap is the same message: if the first was stored,
  // it stands, whichever option the second names.
  return "Your choice may not have been sent: the brain did not answer. Tap it again; if the first went through, that one stands.";
}
