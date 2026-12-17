/**
 * What a tool's own screen (an MCP App) asks the person, drawn: a first call
 * of a tool, words to send as theirs, a link to open, and the tools they
 * refused. Each is asked in the dashboard's own words; the app names what it
 * wants and nothing more. The queue behind them is lib/app-questions.ts.
 */
import { Check, MessageSquare, ShieldAlert } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";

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
import type { Consent } from "@/lib/app-calls";

/**
 * How long a question is shown before an answer counts, in milliseconds: a
 * click meant for the question before, or a double click, does not answer one
 * the person has not read.
 */
export const READ_FIRST = 300;

/** The most of one argument shown at first; the rest is counted, and shown on asking. */
export const SHOWN_CHARS = 10_000;

/** Whether what was just drawn has been on screen long enough for an answer to count. */
function useReadFirst(): boolean {
  const [read, setRead] = useState(false);
  useEffect(() => {
    const t = window.setTimeout(() => setRead(true), READ_FIRST);
    return () => window.clearTimeout(t);
  }, []);
  return read;
}

/** Text an app sent, cut where it is long without splitting a character, then marked. */
function cut(v: string, all: boolean): { text: string; more: number } {
  if (all || v.length <= SHOWN_CHARS) return { text: shownText(v), more: 0 };
  let end = SHOWN_CHARS;
  // Not between the halves of a surrogate pair.
  const last = v.charCodeAt(end - 1);
  if (last >= 0xd800 && last <= 0xdbff) end--;
  return { text: shownText(v.slice(0, end)), more: v.length - end };
}

function moreText(more: number): string {
  return `… and ${more.toLocaleString()} more ${more === 1 ? "character" : "characters"}`;
}

/** Answers a thumb finds on a phone, as a choice's are, and that look held while they are. */
const ANSWER = "h-10 aria-disabled:opacity-50 max-sm:h-11 max-sm:text-base";

/** A question's heading takes focus when it appears: it is news, and is read before a button is. */
function useFocusOnShow() {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus();
  }, []);
  return heading;
}

/**
 * The person's yes to the app's first call of a tool. Every argument is
 * shown with its whole name, in a box that scrolls; a long value says how
 * much more there is and shows it on asking.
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
  const read = useReadFirst();
  const titleId = useId();
  const entries = Object.entries(args);
  const answer = (c: Consent | "no") => {
    if (read) onAnswer(c);
  };
  const toolShown = shownText(tool);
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
          {server} · {toolShown}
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
          Allow its {toolShown} calls for the rest of this conversation
        </label>
      </div>
    </section>
  );
}

function ArgRow({ name, value }: { name: string; value: unknown }) {
  const [all, setAll] = useState(false);
  const raw = useMemo(
    () => (typeof value === "string" ? value : (JSON.stringify(value, null, 2) ?? String(value))),
    [value],
  );
  const shown = useMemo(() => cut(raw, all), [raw, all]);
  const key = useMemo(() => shownText(name), [name]);
  return (
    <>
      {/* The whole name: one cut short could hide what its value is for. */}
      <dt className="text-muted-foreground [overflow-wrap:anywhere]">{key}</dt>
      <dd className="m-0 whitespace-pre-wrap break-words font-mono">
        {shown.text}
        {shown.more > 0 ? (
          <>
            <span className="text-muted-foreground">{moreText(shown.more)}</span>{" "}
            <button
              type="button"
              className="font-sans text-primary underline-offset-2 hover:underline"
              onClick={() => setAll(true)}
            >
              Show the rest
            </button>
          </>
        ) : null}
      </dd>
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
  const read = useReadFirst();
  const titleId = useId();
  // A message is at most MAX_MESSAGE characters, so it is shown whole.
  const shown = useMemo(() => shownText(text), [text]);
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
        {shown}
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

/** The tools the person said no to in this screen: refused without asking, until asked again. */
export function AppRefused({
  tools,
  onAskAgain,
}: {
  tools: string[];
  onAskAgain: (tool: string) => void;
}) {
  if (tools.length === 0) return null;
  return (
    <ul aria-label="Tools you did not allow" className="m-0 list-none space-y-0.5 p-0">
      {tools.map((t) => (
        <li
          key={t}
          data-app-refused={t}
          className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground"
        >
          <span>
            You did not allow <span className="font-mono">{shownText(t)}</span>: its calls from this
            screen are refused without asking.
          </span>
          <button
            type="button"
            className="min-h-6 text-primary underline-offset-2 hover:underline max-sm:min-h-11"
            onClick={() => onAskAgain(t)}
          >
            Ask me again
          </button>
        </li>
      ))}
    </ul>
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
        {/* One body a link: its wait before Open counts starts with it. */}
        {link === null ? null : (
          <LinkBody key={link} link={link} name={name} server={server} onAnswer={onAnswer} />
        )}
      </DialogContent>
    </Dialog>
  );
}

function LinkBody({
  link,
  name,
  server,
  onAnswer,
}: {
  link: string;
  name: string;
  server: string;
  onAnswer: (open: boolean) => void;
}) {
  const read = useReadFirst();
  return (
    <>
      <DialogHeader>
        <DialogTitle>Open this link?</DialogTitle>
        <DialogDescription>
          {name}, an app from {server}, asked to open it in a new tab.
        </DialogDescription>
      </DialogHeader>
      <p className="m-0 break-all rounded-lg bg-card px-3 py-2 font-mono text-xs">
        {shownText(link)}
      </p>
      <DialogFooter>
        <Button variant="outline" className="max-sm:h-11" onClick={() => onAnswer(false)}>
          Cancel
        </Button>
        <Button
          className="aria-disabled:opacity-50 max-sm:h-11"
          aria-disabled={!read}
          onClick={() => {
            if (read) onAnswer(true);
          }}
        >
          Open
        </Button>
      </DialogFooter>
    </>
  );
}
