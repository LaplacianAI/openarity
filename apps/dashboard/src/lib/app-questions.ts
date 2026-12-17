/**
 * The questions one frame of a tool's own screen (an MCP App) has for the
 * person: shown one at a time, in the order asked, three at most waiting. A
 * tool the person said no to is not asked about again in that frame until
 * they say to ask again. One link is asked about at a time. Everything still
 * waiting is answered no when the frame goes.
 */
import { useCallback, useRef, useState } from "react";

import type { CallAnswer, Consent } from "@/lib/app-calls";

/** The most questions one app may have waiting; past it, what it asks is refused unasked. */
export const MOST_WAITING = 3;

/** A question as it is drawn: what is asked, and nothing that answers it. */
export type Question =
  | { id: number; kind: "call"; tool: string; args: Record<string, unknown> }
  | { id: number; kind: "say"; text: string };

type Waiting =
  | { kind: "call"; question: Extract<Question, { kind: "call" }>; answer: (a: CallAnswer) => void }
  | { kind: "say"; question: Extract<Question, { kind: "say" }>; answer: (send: boolean) => void };

function answerNo(w: Waiting) {
  if (w.kind === "call") w.answer("no");
  else w.answer(false);
}

export function useQuestions() {
  const waiting = useRef<Waiting[]>([]);
  const refusedSet = useRef(new Set<string>());
  const next = useRef(1);
  const [shown, setShown] = useState<Question | null>(null);
  const [refused, setRefused] = useState<string[]>([]);
  const [link, setLink] = useState<string | null>(null);
  const linkAnswer = useRef<((open: boolean) => void) | null>(null);

  // The first that still needs asking: a call of a tool refused meanwhile is answered no.
  const showFirst = useCallback(() => {
    for (;;) {
      const first = waiting.current[0];
      if (first?.kind === "call" && refusedSet.current.has(first.question.tool)) {
        waiting.current.shift();
        first.answer("no");
        continue;
      }
      setShown(first?.question ?? null);
      return;
    }
  }, []);

  const wait = useCallback(
    (w: Waiting): boolean => {
      if (waiting.current.length >= MOST_WAITING) return false;
      waiting.current.push(w);
      if (waiting.current.length === 1) showFirst();
      return true;
    },
    [showFirst],
  );

  const call = useCallback(
    (tool: string, args: Record<string, unknown>) =>
      new Promise<CallAnswer>((resolve) => {
        if (refusedSet.current.has(tool)) return resolve("no");
        const question = { id: next.current++, kind: "call" as const, tool, args };
        if (!wait({ kind: "call", question, answer: resolve })) resolve("busy");
      }),
    [wait],
  );

  const say = useCallback(
    (text: string) =>
      new Promise<boolean>((resolve) => {
        const question = { id: next.current++, kind: "say" as const, text };
        if (!wait({ kind: "say", question, answer: resolve })) resolve(false);
      }),
    [wait],
  );

  // A link is a dialog of its own, and one at a time: a second while one is
  // shown is not opened, so the address under Open never changes.
  const openLink = useCallback(
    (url: string) =>
      new Promise<boolean>((resolve) => {
        if (linkAnswer.current !== null) return resolve(false);
        linkAnswer.current = resolve;
        setLink(url);
      }),
    [],
  );

  const answerCall = useCallback(
    (a: Consent | "no") => {
      const first = waiting.current[0];
      if (first?.kind !== "call") return;
      waiting.current.shift();
      if (a === "no" && !refusedSet.current.has(first.question.tool)) {
        refusedSet.current.add(first.question.tool);
        setRefused([...refusedSet.current]);
      }
      first.answer(a);
      showFirst();
    },
    [showFirst],
  );

  const answerSay = useCallback(
    (send: boolean) => {
      const first = waiting.current[0];
      if (first?.kind !== "say") return;
      waiting.current.shift();
      first.answer(send);
      showFirst();
    },
    [showFirst],
  );

  const answerLink = useCallback((open: boolean) => {
    const answer = linkAnswer.current;
    linkAnswer.current = null;
    setLink(null);
    answer?.(open);
  }, []);

  /** The person takes back a no: the tool's next call is asked about again. */
  const forget = useCallback((tool: string) => {
    refusedSet.current.delete(tool);
    setRefused([...refusedSet.current]);
  }, []);

  const clear = useCallback(() => {
    const all = waiting.current;
    waiting.current = [];
    refusedSet.current.clear();
    for (const w of all) answerNo(w);
    setShown(null);
    setRefused([]);
    linkAnswer.current?.(false);
    linkAnswer.current = null;
    setLink(null);
  }, []);

  return {
    /** What is drawn: the question at the front, the link asked about, the tools refused. */
    shown,
    link,
    refused,
    /** What the app's bridge asks with. */
    ask: { call, say, openLink },
    /** What the person's answers go to. */
    answer: { call: answerCall, say: answerSay, link: answerLink, forget },
    /** Answers everything still waiting no, for a frame that is gone. */
    clear,
  };
}

export type Questions = ReturnType<typeof useQuestions>;
