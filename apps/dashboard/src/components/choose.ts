/**
 * Answering what runs show in a conversation: a tap on a surface sent as a
 * message with its choice, under one key a surface, so a double tap or a
 * retry is one message.
 */
import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";

import { sendSessionMessage, stored } from "@/api";
import { choiceRefusal } from "@/lib/ask";
import { choiceKey } from "@/lib/surface";

/** Taps on what runs show in a conversation: what is being sent, and what failed, by surface. */
export type Choosing = {
  choose: (ref: string, options: number[]) => void;
  sending: Record<string, number[]>;
  errors: Record<string, string>;
};

/**
 * How long a stored choice may take to stream back before the options stop
 * saying "Sending": the stream may be down, and only a reload would show it.
 */
export const STALLED_MS = 20_000;

/** Said when the brain stored a choice the stream has not brought back. */
export const STALLED = "Your choice was sent but has not shown here yet. Reload to see it.";

/**
 * Sends a tap on a surface. It stays sending until the stream brings the
 * message back, which is what settles it, or until STALLED_MS, when it says
 * so. A refusal or a failed send says why and offers the options again.
 * Nothing is retried by itself.
 */
export function useChoose(teamId: string, sessionId: string): Choosing {
  const qc = useQueryClient();
  const [sending, setSending] = useState<Record<string, number[]>>({});
  const [errors, setErrors] = useState<Record<string, string>>({});
  const timers = useRef(new Map<string, ReturnType<typeof setTimeout>>());
  useEffect(() => {
    const all = timers.current;
    return () => {
      for (const t of all.values()) clearTimeout(t);
    };
  }, []);
  const fail = useCallback((ref: string, why: string) => {
    setSending(({ [ref]: _, ...rest }) => rest);
    setErrors((e) => ({ ...e, [ref]: why }));
  }, []);
  const choose = useCallback(
    (ref: string, options: number[]) => {
      clearTimeout(timers.current.get(ref));
      setErrors(({ [ref]: _, ...rest }) => rest);
      setSending((s) => ({ ...s, [ref]: options }));
      sendSessionMessage(teamId, sessionId, {
        key: choiceKey(ref),
        choice: { surface: ref, options },
      }).then(
        (said) => {
          if (!stored(said)) {
            fail(ref, choiceRefusal({ reason: said.unanswered ?? "" }));
            return;
          }
          // Once settled, the surface no longer reads this.
          timers.current.set(
            ref,
            setTimeout(() => fail(ref, STALLED), STALLED_MS),
          );
          void qc.invalidateQueries({ queryKey: ["sessions", teamId] });
          void qc.invalidateQueries({ queryKey: ["runs", teamId] });
        },
        (error: unknown) => fail(ref, choiceRefusal({ error })),
      );
    },
    [qc, teamId, sessionId, fail],
  );
  return { choose, sending, errors };
}
