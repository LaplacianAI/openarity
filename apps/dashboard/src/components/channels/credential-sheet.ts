/**
 * What the connect and bot sheets share: a draft typed in the sheet, the
 * sentence saying why it can't be sent, the brain's answer once it is, and a
 * close that asks once before it loses something that can't be had again.
 * Typed credentials live only in this state, never in the query cache.
 */
import { useState } from "react";

/** What a sheet's close loses, in the sentence it asks with. */
export const SECRET_GOES =
  "The signing secret can't be shown again once this closes. Close again if it is stored.";
export const TYPED_GOES =
  "What you typed, the token too, is forgotten once this closes. Close again to drop it.";

/** How a sheet is being closed: dismissed (Escape, outside), Cancel, or the result's own button. */
export type Closing = "dismiss" | "cancel" | "done";

export function useCredentialSheet<D extends object, M>(empty: D) {
  const [draft, setDraft] = useState<D>(empty);
  const [problem, setProblem] = useState<string | null>(null);
  const [pending, setPending] = useState(false);
  const [made, setMade] = useState<M | null>(null);
  const [warning, setWarning] = useState<string | null>(null);

  const set = (patch: Partial<D>) => {
    setDraft((d) => ({ ...d, ...patch }));
    setProblem(null);
    setWarning(null);
  };

  /** Starts over from a draft: on open, and once closed. */
  const reset = (to: D = empty) => {
    setDraft(to);
    setProblem(null);
    setPending(false);
    setMade(null);
    setWarning(null);
  };

  /** Sends a request; a refusal is said in the sheet. The answer, or null when refused. */
  const send = async (call: () => Promise<M>): Promise<M | null> => {
    setPending(true);
    setProblem(null);
    try {
      return await call();
    } catch (err) {
      setProblem(err instanceof Error ? err.message : String(err));
      return null;
    } finally {
      setPending(false);
    }
  };

  /**
   * Whether the sheet may close now. A secret shown once asks first however
   * it closes, but for its own "I have stored it"; typed credentials ask
   * first only when the sheet is dismissed, as Cancel already means it.
   * Asked once: closing again goes.
   */
  const mayClose = (how: Closing, loses: { secret: boolean; typed: boolean }): boolean => {
    const why =
      loses.secret && how !== "done"
        ? SECRET_GOES
        : loses.typed && how === "dismiss"
          ? TYPED_GOES
          : null;
    if (why && warning === null) {
      setWarning(why);
      return false;
    }
    return true;
  };

  return {
    draft,
    set,
    problem,
    setProblem,
    pending,
    made,
    setMade,
    warning,
    reset,
    send,
    mayClose,
  };
}
