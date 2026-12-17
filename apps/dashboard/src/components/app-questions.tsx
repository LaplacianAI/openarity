/**
 * What a tool's own screen (an MCP App) asks the person, drawn: a first call
 * of a tool, words to send as theirs, a link to open, and the tools they
 * refused. Each is asked in the dashboard's own words; the app names what it
 * wants and nothing more. The queue behind them is lib/app-questions.ts.
 */
import { Check, MessageSquare, ShieldAlert } from "lucide-react";
import { type ReactNode, useEffect, useId, useMemo, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import type { Consent } from "@/lib/app-calls";
import { READ_FIRST_MS, SHOWN_CHARS } from "@/lib/app-limits";
import { shownName, shownStart, shownText } from "@/lib/shown-text";
import { cn } from "@/lib/utils";

/** Whether what was just drawn has been on screen long enough for an answer to count. */
function useReadFirst(): boolean {
  const [read, setRead] = useState(false);
  useEffect(() => {
    const t = window.setTimeout(() => setRead(true), READ_FIRST_MS);
    return () => window.clearTimeout(t);
  }, []);
  return read;
}

function moreText(more: number): string {
  return `… and ${more.toLocaleString()} more ${more === 1 ? "character" : "characters"}`;
}

/** Answers a thumb finds on a phone, as a choice's are, and that look held while they are. */
const ANSWER = "h-10 aria-disabled:opacity-50 max-sm:h-11 max-sm:text-base";

/** A link-like control in a quiet line: big enough to hit with a pointer, and with a thumb. */
const QUIET_ACTION = "min-h-8 text-primary underline-offset-2 hover:underline max-sm:min-h-11";

/** An answer that counts only once what it answers has been read: held until then, and said to be. */
function Answer({
  read,
  onPress,
  variant = "outline",
  className = ANSWER,
  children,
}: {
  read: boolean;
  onPress: () => void;
  variant?: "outline" | "default";
  className?: string;
  children: ReactNode;
}) {
  return (
    <Button
      variant={variant}
      className={className}
      aria-disabled={!read}
      onClick={() => {
        if (read) onPress();
      }}
    >
      {children}
    </Button>
  );
}

/**
 * The frame every question shares: an Ochre mark and a heading that takes
 * focus when it appears, what is asked, and two answers that count only once
 * it has been read. Pinned, the answers stay in sight at the foot of the box
 * that scrolls it, as in full screen on a short window.
 */
function QuestionShell({
  icon,
  title,
  kind,
  pinned,
  children,
  answers,
}: {
  icon: ReactNode;
  title: string;
  kind: Record<string, string>;
  pinned: boolean;
  children: ReactNode;
  answers: (read: boolean) => ReactNode;
}) {
  const heading = useRef<HTMLHeadingElement>(null);
  const read = useReadFirst();
  const titleId = useId();
  // The question is news: it is read, and focus waits on it rather than on a button.
  useEffect(() => {
    heading.current?.focus();
  }, []);
  return (
    <section
      aria-labelledby={titleId}
      {...kind}
      className="max-w-[75ch] space-y-2.5 rounded-lg bg-card px-4 py-3 text-sm"
    >
      <h3
        id={titleId}
        ref={heading}
        tabIndex={-1}
        className="m-0 flex items-center gap-2 text-sm font-medium outline-none"
      >
        {icon}
        {title}
      </h3>
      {children}
      <div
        className={cn(
          "flex flex-wrap items-center gap-2",
          // Sticky edges are measured inside the scroller's padding: -bottom-3
          // takes it to the very foot, so nothing scrolls past underneath.
          pinned && "sticky -bottom-3 -mx-4 -mb-3 bg-card px-4 pt-2 pb-3",
        )}
      >
        {answers(read)}
      </div>
    </section>
  );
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
  pinned = false,
  onAnswer,
}: {
  name: string;
  server: string;
  tool: string;
  args: Record<string, unknown>;
  pinned?: boolean;
  onAnswer: (c: Consent | "no") => void;
}) {
  const [always, setAlways] = useState(false);
  const box = useRef<HTMLDListElement>(null);
  // Whole, not cut: a yes is to this name, so two that start alike must not look alike.
  const toolShown = useMemo(() => shownText(tool), [tool]);
  const entries = Object.entries(args);
  return (
    <QuestionShell
      icon={<ShieldAlert aria-hidden className="size-4 shrink-0 text-waiting" />}
      title={`${name} wants to call a tool`}
      kind={{ "data-consent": tool }}
      pinned={pinned}
      answers={(read) => (
        <>
          <Answer read={read} onPress={() => onAnswer(always ? "conversation" : "once")}>
            <Check aria-hidden />
            Allow
          </Answer>
          <Answer read={read} onPress={() => onAnswer("no")}>
            Don't allow
          </Answer>
          <label className="flex min-h-10 min-w-0 items-center gap-2 text-xs text-muted-foreground max-sm:min-h-11">
            <input
              type="checkbox"
              checked={always}
              onChange={(e) => setAlways(e.target.checked)}
              className="size-4 shrink-0 accent-[var(--primary)]"
            />
            <span className="min-w-0 [overflow-wrap:anywhere]">
              Allow its {toolShown} calls for the rest of this conversation
            </span>
          </label>
        </>
      )}
    >
      <dl
        ref={box}
        // A box that scrolls is reached by keyboard; pinned, the box around it
        // scrolls instead, and this one only takes focus when the rest is shown.
        tabIndex={pinned ? -1 : 0}
        aria-label="The call"
        className={cn(
          "relative m-0 grid grid-cols-[fit-content(16ch)_minmax(0,1fr)] gap-x-3 gap-y-0.5 rounded-lg bg-background px-3 py-2 text-xs outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50",
          // Pinned, the box around it scrolls: one scroller, not two.
          pinned ? "" : "relative max-h-60 overflow-auto",
        )}
      >
        <dt className="text-muted-foreground">Tool</dt>
        <dd className="m-0 font-mono [overflow-wrap:anywhere]">
          {server} · {toolShown}
        </dd>
        {entries.map(([k, v]) => (
          <ArgRow key={k} name={k} value={v} onShown={() => box.current?.focus()} />
        ))}
      </dl>
    </QuestionShell>
  );
}

function ArgRow({
  name,
  value,
  onShown,
}: {
  name: string;
  value: unknown;
  /** The rest was shown: the button that asked is gone, and focus stays in the call. */
  onShown: () => void;
}) {
  const [all, setAll] = useState(false);
  const raw = useMemo(
    () => (typeof value === "string" ? value : (JSON.stringify(value, null, 2) ?? String(value))),
    [value],
  );
  const shown = useMemo(
    () => (all ? { text: shownText(raw), more: 0 } : shownStart(raw, SHOWN_CHARS)),
    [raw, all],
  );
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
              className={cn("font-sans", QUIET_ACTION)}
              onClick={() => {
                setAll(true);
                onShown();
              }}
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
  pinned = false,
  onAnswer,
}: {
  name: string;
  text: string;
  pinned?: boolean;
  onAnswer: (send: boolean) => void;
}) {
  // A message is at most MAX_MESSAGE characters, so it is shown whole.
  const shown = useMemo(() => shownText(text), [text]);
  return (
    <QuestionShell
      icon={<MessageSquare aria-hidden className="size-4 shrink-0 text-waiting" />}
      title={`${name} wants to send this as you`}
      kind={{ "data-app-say": "" }}
      pinned={pinned}
      answers={(read) => (
        <>
          <Answer read={read} onPress={() => onAnswer(true)}>
            Send
          </Answer>
          <Answer read={read} onPress={() => onAnswer(false)}>
            Don't send
          </Answer>
        </>
      )}
    >
      <p
        // A box that scrolls is reached by keyboard; pinned, the box around it scrolls instead.
        tabIndex={pinned ? undefined : 0}
        className={cn(
          "relative m-0 whitespace-pre-wrap break-words rounded-lg bg-background px-3 py-2 outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50",
          pinned ? "" : "relative max-h-60 overflow-auto",
        )}
      >
        {shown}
      </p>
      <p className="m-0 text-xs text-muted-foreground">
        It goes into this conversation as your message, as shown here, and the agent answers it.
      </p>
    </QuestionShell>
  );
}

/**
 * What this screen asked that was refused without asking: the tools the
 * person said no to, until they say to ask again; and calls too large to show.
 */
export function AppRefused({
  name,
  tools,
  tooLarge,
  onAskAgain,
}: {
  name: string;
  tools: string[];
  tooLarge: string[];
  onAskAgain: (tool: string) => void;
}) {
  if (tools.length === 0 && tooLarge.length === 0) return null;
  return (
    <ul aria-label="Calls refused without asking" className="m-0 list-none space-y-0.5 p-0">
      {tools.map((t) => (
        <li
          key={`no ${t}`}
          data-app-refused={t}
          className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground"
        >
          <span className="min-w-0">
            You did not allow{" "}
            <span className="font-mono [overflow-wrap:anywhere]">{shownName(t)}</span>: its calls
            from this screen are refused without asking.
          </span>
          <button type="button" className={QUIET_ACTION} onClick={() => onAskAgain(t)}>
            Ask me again
          </button>
        </li>
      ))}
      {tooLarge.map((t) => (
        <li key={`large ${t}`} data-app-too-large={t} className="text-xs text-muted-foreground">
          {name} asked to call{" "}
          <span className="font-mono [overflow-wrap:anywhere]">{shownName(t)}</span> with more than
          can be shown here, so it was not called.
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
          <OpenLinkBody key={link} link={link} name={name} server={server} onAnswer={onAnswer} />
        )}
      </DialogContent>
    </Dialog>
  );
}

/** What the link dialog says and offers: one a link, so its wait starts with it. */
function OpenLinkBody({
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
        <Answer
          read={read}
          onPress={() => onAnswer(true)}
          variant="default"
          className="aria-disabled:opacity-50 max-sm:h-11"
        >
          Open
        </Answer>
      </DialogFooter>
    </>
  );
}
