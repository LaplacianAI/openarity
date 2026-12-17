/**
 * The questions one frame of a tool's own screen (an MCP App) has for the
 * person: shown one at a time, in the order asked, a few at most waiting. A
 * tool the person said no to is not asked about again in that frame until
 * they say to ask again. One link is asked about at a time. Everything still
 * waiting is answered no when the frame goes.
 *
 * The queue is a plain object, the one place this is kept; a component reads
 * it through `useQuestions`.
 */
import { useState, useSyncExternalStore } from "react";

import type { CallAnswer, Consent } from "@/lib/app-calls";
import { MOST_WAITING } from "@/lib/app-limits";

/** A question as it is drawn: what is asked, and nothing that answers it. */
export type Question =
  | { id: number; kind: "call"; tool: string; args: Record<string, unknown> }
  | { id: number; kind: "say"; text: string };

/** What is drawn, as it stands. */
export type Shown = {
  /** The question at the front. */
  question: Question | null;
  /** The link asked about. */
  link: string | null;
  /** The tools the person said no to, in the order they said it. */
  refused: string[];
  /** The tools whose calls were too large to show, so were not made. */
  tooLarge: string[];
};

type Waiting =
  | { kind: "call"; question: Extract<Question, { kind: "call" }>; answer: (a: CallAnswer) => void }
  | { kind: "say"; question: Extract<Question, { kind: "say" }>; answer: (send: boolean) => void };

export class QuestionQueue {
  private waiting: Waiting[] = [];
  private refused: string[] = [];
  private tooLarge: string[] = [];
  private link: { url: string; answer: (open: boolean) => void } | null = null;
  private next = 1;
  // Made from the lists themselves, so nothing reads as changed until one does.
  private shown: Shown = {
    question: null,
    link: null,
    refused: this.refused,
    tooLarge: this.tooLarge,
  };
  private readonly listeners = new Set<() => void>();

  /** For React: told whenever what is drawn changes. */
  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  /** What is drawn now; the same object until something changes. */
  snapshot = (): Shown => this.shown;

  /** A first call of a tool: the person's yes, their no, or too many waiting. */
  call(tool: string, args: Record<string, unknown>): Promise<CallAnswer> {
    return new Promise((answer) => {
      if (this.refused.includes(tool)) return answer("no");
      const question = { id: this.next++, kind: "call" as const, tool, args };
      if (!this.wait({ kind: "call", question, answer })) answer("busy");
    });
  }

  /** Words to send as the person's: whether they said to send them. */
  say(text: string): Promise<boolean> {
    return new Promise((answer) => {
      const question = { id: this.next++, kind: "say" as const, text };
      if (!this.wait({ kind: "say", question, answer })) answer(false);
    });
  }

  /**
   * A link to open: whether the person said to. One at a time: another
   * while one is shown is not opened, so the address under Open never changes.
   */
  openLink(url: string): Promise<boolean> {
    return new Promise((answer) => {
      if (this.link !== null) return answer(false);
      this.link = { url, answer };
      this.changed();
    });
  }

  /** A call too large to show was not made: the person is told which tool. */
  wasTooLarge(tool: string): void {
    if (this.tooLarge.includes(tool)) return;
    this.tooLarge = [...this.tooLarge, tool];
    this.changed();
  }

  answerCall(a: Consent | "no"): void {
    const first = this.waiting[0];
    if (first?.kind !== "call") return;
    this.waiting.shift();
    if (a === "no" && !this.refused.includes(first.question.tool)) {
      this.refused = [...this.refused, first.question.tool];
    }
    first.answer(a);
    this.showFirst();
  }

  answerSay(send: boolean): void {
    const first = this.waiting[0];
    if (first?.kind !== "say") return;
    this.waiting.shift();
    first.answer(send);
    this.showFirst();
  }

  answerLink(open: boolean): void {
    const link = this.link;
    this.link = null;
    this.changed();
    link?.answer(open);
  }

  /** The person takes back a no: the tool's next call is asked about again. */
  askAgain(tool: string): void {
    if (!this.refused.includes(tool)) return;
    this.refused = this.refused.filter((t) => t !== tool);
    this.changed();
  }

  /** Answers everything still waiting no, for a frame that is gone, and forgets the rest. */
  clear(): void {
    const all = this.waiting;
    const link = this.link;
    this.waiting = [];
    // Kept as they are when already empty: nothing drawn changes, nobody is told.
    if (this.refused.length > 0) this.refused = [];
    if (this.tooLarge.length > 0) this.tooLarge = [];
    this.link = null;
    this.changed();
    for (const w of all) {
      if (w.kind === "call") w.answer("no");
      else w.answer(false);
    }
    link?.answer(false);
  }

  private wait(w: Waiting): boolean {
    if (this.waiting.length >= MOST_WAITING) return false;
    this.waiting.push(w);
    if (this.waiting.length === 1) this.showFirst();
    return true;
  }

  // The first that still needs asking: a call of a tool refused meanwhile is answered no.
  private showFirst(): void {
    for (;;) {
      const first = this.waiting[0];
      if (first?.kind === "call" && this.refused.includes(first.question.tool)) {
        this.waiting.shift();
        first.answer("no");
        continue;
      }
      break;
    }
    this.changed();
  }

  private changed(): void {
    const question = this.waiting[0]?.question ?? null;
    const link = this.link?.url ?? null;
    const s = this.shown;
    if (
      s.question === question &&
      s.link === link &&
      s.refused === this.refused &&
      s.tooLarge === this.tooLarge
    ) {
      return;
    }
    this.shown = { question, link, refused: this.refused, tooLarge: this.tooLarge };
    for (const l of this.listeners) l();
  }
}

/** One frame's queue, made once for the screen that shows it, and what it draws now. */
export function useQuestions(): { queue: QuestionQueue; shown: Shown } {
  const [queue] = useState(() => new QuestionQueue());
  const shown = useSyncExternalStore(queue.subscribe, queue.snapshot);
  return { queue, shown };
}
