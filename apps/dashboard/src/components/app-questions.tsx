/**
 * What a tool's own screen (an MCP App) asks the person: a first call of a
 * tool, words to send as theirs, a link to open. Each is asked by the
 * dashboard, in its own words, one at a time; the app names what it wants and
 * nothing more, and hears only the answer.
 */
import { Check, MessageSquare, ShieldAlert } from "lucide-react";
import { useCallback, useEffect, useId, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { shownText } from "@/lib/app-bridge";

/** The person's yes to a first call: this call, or the tool's calls for the rest of the conversation. */
export type Consent = "once" | "conversation";

/** What a call question comes back with: a yes, a no, or too many already waiting. */
export type CallAnswer = Consent | "no" | "busy";

/** The most questions one app may have waiting; past it, what it asks is refused unasked. */
export const MOST_WAITING = 3;

/**
 * How long a question is shown before an answer counts, in milliseconds: a
 * click meant for the question before, or a double click, does not answer one
 * the person has not read.
 */
export const READ_FIRST = 300;

/** A question as it is drawn: what is asked, and nothing that answers it. */
export type Question =
  | { id: number; kind: "call"; tool: string; args: Record<string, unknown> }
  | { id: number; kind: "say"; text: string };

type Waiting =
  | { question: Extract<Question, { kind: "call" }>; answer: (a: CallAnswer) => void }
  | { question: Extract<Question, { kind: "say" }>; answer: (send: boolean) => void };

/** Answers whatever a waiting question is with its no. */
function answerNo(w: Waiting) {
  if (w.question.kind === "call") (w.answer as (a: CallAnswer) => void)("no");
  else (w.answer as (send: boolean) => void)(false);
}

/**
 * The questions one frame of an app has for the person: shown one at a
 * time, in the order asked. A tool the person said no to is not asked about
 * again in that frame. `ask.clear` answers everything no, for a frame that is gone.
 */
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
      if (first?.question.kind === "call" && refusedSet.current.has(first.question.tool)) {
        waiting.current.shift();
        answerNo(first);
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
        if (!wait({ question, answer: resolve })) resolve("busy");
      }),
    [wait],
  );

  const say = useCallback(
    (text: string) =>
      new Promise<boolean>((resolve) => {
        const question = { id: next.current++, kind: "say" as const, text };
        if (!wait({ question, answer: resolve })) resolve(false);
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
      if (first?.question.kind !== "call") return;
      waiting.current.shift();
      if (a === "no" && !refusedSet.current.has(first.question.tool)) {
        refusedSet.current.add(first.question.tool);
        setRefused([...refusedSet.current]);
      }
      (first.answer as (a: CallAnswer) => void)(a);
      showFirst();
    },
    [showFirst],
  );

  const answerSay = useCallback(
    (send: boolean) => {
      const first = waiting.current[0];
      if (first?.question.kind !== "say") return;
      waiting.current.shift();
      (first.answer as (send: boolean) => void)(send);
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
    ask: { call, say, openLink, clear },
    /** What the person's answers go to. */
    answer: { call: answerCall, say: answerSay, link: answerLink },
  };
}

/**
 * Whether a question has been on screen long enough for an answer to count,
 * started again whenever `what` changes.
 */
function useReadFirst(what: unknown): boolean {
  const [read, setRead] = useState(false);
  // biome-ignore lint/correctness/useExhaustiveDependencies: a new question starts the wait again
  useEffect(() => {
    setRead(false);
    const t = window.setTimeout(() => setRead(true), READ_FIRST);
    return () => window.clearTimeout(t);
  }, [what]);
  return read;
}

/** The most of one argument, or of a message, shown; the rest is counted. */
export const SHOWN_CHARS = 10_000;

/** Text an app sent, as the person reads it: marks for what would hide, and a count past the most shown. */
function readable(v: string): string {
  const text = shownText(v);
  if (text.length <= SHOWN_CHARS) return text;
  const more = text.length - SHOWN_CHARS;
  return `${text.slice(0, SHOWN_CHARS)}… and ${more.toLocaleString()} more ${more === 1 ? "character" : "characters"}`;
}

/** Buttons a thumb finds on a phone, as a choice's are. */
const ANSWER = "h-10 max-sm:h-11 max-sm:text-base";

/** A question's heading takes focus when it appears: it is news, and is read before a button is. */
function useFocusOnShow() {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus();
  }, []);
  return heading;
}

/**
 * The person's yes to the app's first call of a tool. Every argument is shown
 * whole, in a box that scrolls, so Allow never covers what was not seen.
 */
export function AppConsent({
  name,
  server,
  tool,
  args,
  onAnswer,
}: {
  name: string;
  server: string;
  tool: string;
  args: Record<string, unknown>;
  onAnswer: (c: Consent | "no") => void;
}) {
  const [always, setAlways] = useState(false);
  const heading = useFocusOnShow();
  const read = useReadFirst(null);
  const titleId = useId();
  const entries = Object.entries(args);
  const answer = (c: Consent | "no") => {
    if (read) onAnswer(c);
  };
  return (
    <section
      aria-labelledby={titleId}
      data-consent={tool}
      className="max-w-[75ch] space-y-2.5 rounded-lg bg-card px-4 py-3 text-sm"
    >
      <h3
        id={titleId}
        ref={heading}
        tabIndex={-1}
        className="m-0 flex items-center gap-2 text-sm font-medium outline-none"
      >
        <ShieldAlert aria-hidden className="size-4 shrink-0 text-waiting" />
        {name} wants to call a tool
      </h3>
      <dl
        // A box that scrolls is reached by keyboard.
        tabIndex={0}
        aria-label="The call"
        className="relative m-0 grid max-h-60 grid-cols-[fit-content(16ch)_minmax(0,1fr)] gap-x-3 gap-y-0.5 overflow-auto rounded-lg bg-background px-3 py-2 text-xs outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        <dt className="text-muted-foreground">Tool</dt>
        <dd className="m-0 font-mono [overflow-wrap:anywhere]">
          {server} · {readable(tool)}
        </dd>
        {entries.map(([k, v]) => (
          <ArgRow key={k} name={k} value={v} />
        ))}
      </dl>
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant="outline"
          className={ANSWER}
          aria-disabled={!read}
          onClick={() => answer(always ? "conversation" : "once")}
        >
          <Check aria-hidden />
          Allow
        </Button>
        <Button
          variant="outline"
          className={ANSWER}
          aria-disabled={!read}
          onClick={() => answer("no")}
        >
          Don't allow
        </Button>
        <label className="flex min-h-10 items-center gap-2 text-xs text-muted-foreground max-sm:min-h-11">
          <input
            type="checkbox"
            checked={always}
            onChange={(e) => setAlways(e.target.checked)}
            className="size-4 accent-[var(--primary)]"
          />
          Allow its {readable(tool)} calls for the rest of this conversation
        </label>
      </div>
    </section>
  );
}

function ArgRow({ name, value }: { name: string; value: unknown }) {
  const text =
    typeof value === "string" ? value : (JSON.stringify(value, null, 2) ?? String(value));
  return (
    <>
      {/* The whole name: one cut short could hide what its value is for. */}
      <dt className="text-muted-foreground [overflow-wrap:anywhere]">{readable(name)}</dt>
      <dd className="m-0 whitespace-pre-wrap break-words font-mono">{readable(text)}</dd>
    </>
  );
}

/** Words the app wants sent as the person's own message, shown whole before they are. */
export function AppSay({
  name,
  text,
  onAnswer,
}: {
  name: string;
  text: string;
  onAnswer: (send: boolean) => void;
}) {
  const heading = useFocusOnShow();
  const read = useReadFirst(null);
  const titleId = useId();
  const answer = (send: boolean) => {
    if (read) onAnswer(send);
  };
  return (
    <section
      aria-labelledby={titleId}
      data-app-say=""
      className="max-w-[75ch] space-y-2.5 rounded-lg bg-card px-4 py-3 text-sm"
    >
      <h3
        id={titleId}
        ref={heading}
        tabIndex={-1}
        className="m-0 flex items-center gap-2 text-sm font-medium outline-none"
      >
        <MessageSquare aria-hidden className="size-4 shrink-0 text-waiting" />
        {name} wants to send this as you
      </h3>
      <p
        // biome-ignore lint/a11y/noNoninteractiveTabindex: a box that scrolls is reached by keyboard
        tabIndex={0}
        className="relative m-0 max-h-60 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-background px-3 py-2 outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        {readable(text)}
      </p>
      <p className="m-0 text-xs text-muted-foreground">
        It goes into this conversation as your message, as shown here, and the agent answers it.
      </p>
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant="outline"
          className={ANSWER}
          aria-disabled={!read}
          onClick={() => answer(true)}
        >
          Send
        </Button>
        <Button
          variant="outline"
          className={ANSWER}
          aria-disabled={!read}
          onClick={() => answer(false)}
        >
          Don't send
        </Button>
      </div>
    </section>
  );
}

/** The tools the person said no to in this screen, which it is refused without asking. */
export function AppRefused({ tools }: { tools: string[] }) {
  if (tools.length === 0) return null;
  return (
    <p data-app-refused="" className="m-0 text-xs text-muted-foreground">
      You did not allow{" "}
      {tools.map((t, i) => (
        <span key={t}>
          {i > 0 ? ", " : null}
          <span className="font-mono">{shownText(t)}</span>
        </span>
      ))}
      . This screen's calls to {tools.length === 1 ? "it" : "them"} are refused without asking until
      it is opened again.
    </p>
  );
}

/** A link the app asked to open, shown whole, with whose app asked, before it is. */
export function OpenLink({
  link,
  name,
  server,
  onAnswer,
}: {
  link: string | null;
  name: string;
  server: string;
  onAnswer: (open: boolean) => void;
}) {
  const read = useReadFirst(link);
  return (
    <Dialog
      open={link !== null}
      onOpenChange={(open) => {
        if (!open) onAnswer(false);
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Open this link?</DialogTitle>
          <DialogDescription>
            {name}, an app from {server}, asked to open it in a new tab.
          </DialogDescription>
        </DialogHeader>
        <p className="m-0 break-all rounded-lg bg-card px-3 py-2 font-mono text-xs">
          {link === null ? null : shownText(link)}
        </p>
        <DialogFooter>
          <Button variant="outline" className="max-sm:h-11" onClick={() => onAnswer(false)}>
            Cancel
          </Button>
          <Button
            className="max-sm:h-11"
            aria-disabled={!read}
            onClick={() => {
              if (read) onAnswer(true);
            }}
          >
            Open
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
