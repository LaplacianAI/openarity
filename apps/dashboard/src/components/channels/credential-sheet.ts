/**
 * What the connect and bot sheets share: a draft typed in the sheet, the
 * sentence saying why it can't be sent, the brain's answer once it is, and a
 * close that asks once before it loses something that can't be had again.
 * Typed credentials live only in this state, never in the query cache, and
 * go when the sheet closes.
 */
import { useRef, useState } from "react";

/** What a sheet's close loses, in the sentence it asks with. */
const SECRET_GOES =
  "The signing secret can't be shown again once this closes. Close again if it is stored.";
const TYPED_GOES =
  "What you typed, the token too, is forgotten once this closes. Close again to drop it.";

/** How a sheet is being closed: dismissed (Escape, outside), Cancel, or the result's own button. */
export type Closing = "dismiss" | "cancel" | "done";

export function useCredentialSheet<D extends object, M>({
  open,
  start,
  onOpen,
  typed,
  secret,
}: {
  /** Whether the sheet is open: each time it opens, it starts again from start(). */
  open: boolean;
  /** The draft it opens on. */
  start: () => D;
  /** What else the sheet starts again on each open, such as its step. */
  onOpen?: () => void;
  /** Whether the draft holds a credential, which a dismissal would lose. */
  typed: (draft: D) => boolean;
  /** Whether the answer shows a secret that can't be shown again. */
  secret: (made: M) => boolean;
}) {
  const [draft, setDraft] = useState<D>(start);
  const [problem, setProblem] = useState<string | null>(null);
  // Whether a request is out: the ref, known at once, refuses a second
  // press before the next render; the state draws it. Only isOut sets them,
  // so they never disagree, and only submit calls it, never a render: a
  // sheet starts afresh only once nothing is out, as leave() refuses before.
  const out = useRef(false);
  const [pending, setPending] = useState(false);
  const isOut = (now: boolean) => {
    out.current = now;
    setPending(now);
  };
  const [made, setMade] = useState<M | null>(null);
  const [warning, setWarning] = useState<string | null>(null);

  const reset = (to: D) => {
    setDraft(to);
    setProblem(null);
    setMade(null);
    setWarning(null);
  };

  // Each open starts afresh from what it opens on: the sheet stays mounted
  // between opens, and the bot it edits may be another one.
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) {
      reset(start());
      onOpen?.();
    }
  }

  const set = (patch: Partial<D>) => {
    setDraft((d) => ({ ...d, ...patch }));
    setProblem(null);
    setWarning(null);
  };

  /** Says why the draft can't be sent, or clears it: whether it can be. */
  const check = (problem: string | null): boolean => {
    setProblem(problem);
    return problem === null;
  };

  /**
   * Sends the request, once: a second while one is out is not sent. The
   * brain's refusal is said in the sheet. The answer, or null when there is
   * none.
   */
  const submit = async (send: () => Promise<M>): Promise<M | null> => {
    if (out.current) return null;
    isOut(true);
    setProblem(null);
    try {
      return await send();
    } catch (err) {
      setProblem(err instanceof Error ? err.message : String(err));
      return null;
    } finally {
      isOut(false);
    }
  };

  /** Shows the brain's answer, forgetting what was typed: it is sent. */
  const show = (answer: M) => {
    reset(start());
    setMade(answer);
  };

  /**
   * Forgets the draft and the answer when nothing is lost by it, and says
   * whether it did, so the sheet may close. Nothing closes while a request is
   * out: its answer may hold a secret shown only once. A secret shown once
   * asks first however it closes, but for its own "I have stored it"; typed
   * credentials ask first only when the sheet is dismissed, as Cancel already
   * means it. Asked once: closing again goes.
   */
  const leave = (how: Closing): boolean => {
    if (out.current) return false;
    const why =
      made !== null && secret(made) && how !== "done"
        ? SECRET_GOES
        : made === null && typed(draft) && how === "dismiss"
          ? TYPED_GOES
          : null;
    if (why && warning === null) {
      setWarning(why);
      return false;
    }
    reset(start());
    return true;
  };

  return {
    draft,
    set,
    problem,
    check,
    pending,
    made,
    show,
    warning,
    submit,
    leave,
  };
}
