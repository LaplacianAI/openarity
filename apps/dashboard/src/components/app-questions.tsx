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

type Waiting =
  | {
      id: number;
      kind: "call";
      tool: string;
      args: Record<string, unknown>;
      answer: (a: CallAnswer) => void;
    }
  | { id: number; kind: "say"; text: string; answer: (send: boolean) => void };

/**
 * The questions one frame of an app has for the person: shown one at a
 * time, in the order asked. A tool the person said no to is not asked about
 * again in that frame. `clear` answers everything no, for a frame that is gone.
 */
export function useQuestions() {
  const waiting = useRef<Waiting[]>([]);
  const refused = useRef(new Set<string>());
  const next = useRef(1);
  const [shown, setShown] = useState<Waiting | null>(null);
  const [link, setLink] = useState<string | null>(null);
  const linkAnswer = useRef<((open: boolean) => void) | null>(null);

  // The first that still needs asking: a call of a tool refused meanwhile is answered no.
  const showFirst = useCallback(() => {
    for (;;) {
      const first = waiting.current[0];
      if (first?.kind === "call" && refused.current.has(first.tool)) {
        waiting.current.shift();
        first.answer("no");
        continue;
      }
      setShown(first ?? null);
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

  const askCall = useCallback(
    (tool: string, args: Record<string, unknown>) =>
      new Promise<CallAnswer>((resolve) => {
        if (refused.current.has(tool)) return resolve("no");
        if (!wait({ id: next.current++, kind: "call", tool, args, answer: resolve })) {
          resolve("busy");
        }
      }),
    [wait],
  );

  const askSay = useCallback(
    (text: string) =>
      new Promise<boolean>((resolve) => {
        if (!wait({ id: next.current++, kind: "say", text, answer: resolve })) resolve(false);
      }),
    [wait],
  );

  const answerCall = useCallback(
    (a: Consent | "no") => {
      const first = waiting.current[0];
      if (first?.kind !== "call") return;
      waiting.current.shift();
      if (a === "no") refused.current.add(first.tool);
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

  // A link is a dialog of its own: a second replaces the first, which is not opened.
  const askLink = useCallback(
    (url: string) =>
      new Promise<boolean>((resolve) => {
        linkAnswer.current?.(false);
        linkAnswer.current = resolve;
        setLink(url);
      }),
    [],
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
    refused.current.clear();
    for (const w of all) {
      if (w.kind === "call") w.answer("no");
      else w.answer(false);
    }
    setShown(null);
    linkAnswer.current?.(false);
    linkAnswer.current = null;
    setLink(null);
  }, []);

  return { shown, link, askCall, askSay, askLink, answerCall, answerSay, answerLink, clear };
}

/** The most of one argument, or of a message, shown; the rest is counted. */
const SHOWN_CHARS = 10_000;

/** Text an app sent, as the person reads it: marks for what would hide, and a count past the most shown. */
function readable(v: string): string {
  const text = shownText(v);
  return text.length > SHOWN_CHARS
    ? `${text.slice(0, SHOWN_CHARS)}… and ${(text.length - SHOWN_CHARS).toLocaleString()} more characters`
    : text;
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
  const titleId = useId();
  const entries = Object.entries(args);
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
        className="relative m-0 grid max-h-60 grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5 overflow-auto rounded-lg bg-background px-3 py-2 text-xs outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        <dt className="text-muted-foreground">Tool</dt>
        <dd className="m-0 break-all font-mono">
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
          onClick={() => onAnswer(always ? "conversation" : "once")}
        >
          <Check aria-hidden />
          Allow
        </Button>
        <Button variant="outline" className={ANSWER} onClick={() => onAnswer("no")}>
          Don't allow
        </Button>
        <label className="flex min-h-10 items-center gap-2 text-xs text-muted-foreground">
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
      <dt className="max-w-[16ch] truncate text-muted-foreground" title={shownText(name)}>
        {shownText(name)}
      </dt>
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
  const titleId = useId();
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
        It goes into this conversation as your message, and the agent answers it.
      </p>
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="outline" className={ANSWER} onClick={() => onAnswer(true)}>
          Send
        </Button>
        <Button variant="outline" className={ANSWER} onClick={() => onAnswer(false)}>
          Don't send
        </Button>
      </div>
    </section>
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
          <Button variant="outline" onClick={() => onAnswer(false)}>
            Cancel
          </Button>
          <Button onClick={() => onAnswer(true)}>Open</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
