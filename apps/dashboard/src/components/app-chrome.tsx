/**
 * The chrome around a tool's own screen (an MCP App), and the states it is
 * drawn in when its screen is not: opening, its words, did not open, and what
 * it called. The words each state says are here too, for the gallery to say
 * the same.
 */
import { AppWindow, Check, Info, Maximize2, Minimize2, RotateCw, X } from "lucide-react";
import { type ReactNode, type Ref, useEffect, useId, useRef, useState } from "react";

import { Button } from "@/components/ui/button";
import { absoluteTime } from "@/lib/format";
import type { AppCalled } from "@/lib/session-stream";
import { shownName } from "@/lib/shown-text";
import { cn } from "@/lib/utils";

/** Why a screen whose page the brain does not have is the tool's words. */
export function appOffText(server: string): string {
  return `${server}'s apps are off, or this screen is no longer kept, so this is what its tool said in words.`;
}

/** Why a screen that did not open is the tool's words. */
export function notOpenedText(tool: string): string {
  return `${tool} did not open: the apps' address did not answer.`;
}

/** Why no screen is shown where this openarity has no apps address. */
export const NO_APPS_TEXT =
  "This openarity does not show apps, so this is what the tool said in words.";

/** Why no screen is shown where the apps address is the dashboard's own. */
export const AT_HOME_TEXT =
  "This openarity's apps address is the dashboard's own, where an app is not kept apart, so this is what the tool said in words.";

/** Why no screen is shown on a page that frames none. */
export const IN_WORDS_TEXT =
  "This screen opens in its conversation, so this is what the tool said in words.";

/** What calls the brain is pacing read while they wait. */
export function pacedText(tool: string, calls = 1): string {
  return calls === 1
    ? `${tool} is waiting: openarity is pacing this conversation's app calls, and tries again by itself.`
    : `${calls} of ${tool}'s calls are waiting: openarity is pacing this conversation's app calls, and tries each again by itself.`;
}

/**
 * Calls the brain is pacing: that they wait, and a way to stop waiting for
 * all of them. What a screen reader hears is a status of its own, there
 * before anything waits (see `Framed`).
 */
export function AppPaced({
  tool,
  calls,
  onStop,
}: {
  tool: string;
  calls: number;
  onStop: () => void;
}) {
  return (
    <p className="m-0 flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
      <span>{pacedText(tool, calls)}</span>
      <button
        type="button"
        className="min-h-8 text-primary underline-offset-2 hover:underline max-sm:min-h-11"
        onClick={onStop}
      >
        {calls === 1 ? "Stop waiting" : "Stop waiting for them"}
      </button>
    </p>
  );
}

/** The app's chrome: its name, its server, what it may reach, and full screen. */
export function AppFigure({
  ref,
  name,
  server,
  domains,
  fullscreen = false,
  fullscreenRef,
  onFullscreen,
  footer,
  tray,
  children,
}: {
  ref?: Ref<HTMLElement>;
  name: string;
  server: string;
  domains: string[];
  fullscreen?: boolean;
  fullscreenRef?: Ref<HTMLButtonElement>;
  onFullscreen?: () => void;
  footer?: ReactNode;
  /**
   * What the app asks the person, and the lines about its calls, drawn at
   * the screen's foot: in the same place inline and in full screen, so a
   * question is never drawn again when the screen changes size.
   */
  tray?: ReactNode;
  children: ReactNode;
}) {
  const [about, setAbout] = useState(false);
  const aboutId = useId();
  const captionId = useId();
  return (
    <figure
      ref={ref}
      aria-labelledby={captionId}
      data-app={name}
      className={cn(
        "m-0 flex flex-col overflow-hidden bg-background shadow-[inset_0_0_0_1px_var(--sheet-edge)]",
        fullscreen
          ? "fixed inset-0 z-50 pt-[env(safe-area-inset-top)] pr-[env(safe-area-inset-right)] pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)]"
          : "rounded-lg",
      )}
    >
      <div className="flex min-h-10 items-center gap-2 bg-card py-1 pr-1 pl-3 text-xs text-muted-foreground">
        <AppWindow aria-hidden className="size-4 shrink-0 text-foreground" />
        <figcaption id={captionId} className="flex min-w-0 items-baseline gap-2">
          <span className="min-w-0 truncate text-sm font-medium text-foreground">{name}</span>{" "}
          <span className="min-w-0 truncate">from {server}</span>
        </figcaption>
        <span className="ml-auto flex shrink-0 items-center">
          <Button
            variant="ghost"
            size="icon"
            className="max-sm:size-11"
            aria-label="What this app may reach"
            aria-expanded={about}
            aria-controls={aboutId}
            onClick={() => setAbout((a) => !a)}
          >
            <Info aria-hidden />
          </Button>
          {onFullscreen ? (
            <Button
              ref={fullscreenRef}
              variant="ghost"
              size="icon"
              className="max-sm:size-11"
              aria-label={fullscreen ? "Leave full screen" : "Open full screen"}
              onClick={onFullscreen}
            >
              {fullscreen ? <Minimize2 aria-hidden /> : <Maximize2 aria-hidden />}
            </Button>
          ) : null}
        </span>
      </div>
      {about ? (
        <div
          id={aboutId}
          className="border-b border-rule bg-card px-3 pb-2 text-xs text-muted-foreground"
        >
          {domains.length === 0 ? (
            <p className="m-0">
              It runs apart from the dashboard and reaches nothing on the internet: only {server}'s
              tools, through openarity.
            </p>
          ) : (
            <>
              <p className="m-0">
                It runs apart from the dashboard and calls {server}'s tools through openarity. It
                asked to reach:
              </p>
              <ul className="m-0 mt-1 list-none space-y-0.5 p-0 font-mono">
                {domains.map((d) => (
                  <li key={d} className="break-all">
                    {d}
                  </li>
                ))}
              </ul>
            </>
          )}
        </div>
      ) : null}
      <div className={cn("min-h-0", fullscreen && "flex flex-1 flex-col")}>{children}</div>
      {footer ? (
        <div className="border-t border-rule px-3 py-2 text-xs text-muted-foreground">{footer}</div>
      ) : null}
      {tray !== undefined ? (
        // Drawn only while it holds something; in full screen it scrolls,
        // past half the window, so the app keeps the rest.
        <div
          className={cn(
            "relative shrink-0 space-y-2 border-t border-rule bg-background p-3 empty:hidden",
            // On a short window (a phone on its side) it takes less, so the app keeps
            // room to be seen; its answers stay pinned in sight either way.
            fullscreen &&
              "relative max-h-[50dvh] overflow-y-auto [@media(max-height:480px)]:max-h-[38dvh]",
          )}
        >
          {tray}
        </div>
      ) : null}
    </figure>
  );
}

/** While the app opens: its space held at the height it will most likely take. */
export function AppOpening({ name, height }: { name: string; height?: number }) {
  return (
    <div
      role="status"
      aria-label={`Opening ${name}`}
      className="flex flex-col gap-2.5 p-5"
      style={height === undefined ? undefined : { height }}
    >
      <span className="block h-3.5 w-2/5 rounded bg-muted" />
      <span className="block min-h-0 flex-1 rounded bg-muted" />
      <span className="text-xs text-muted-foreground">Opening {name}…</span>
    </div>
  );
}

/** The tool's words, standing in for a screen that is not shown, and why. */
export function AppWords({ words, children }: { words: string; children: ReactNode }) {
  return (
    <div className="space-y-2 p-4 text-sm">
      {words !== "" ? (
        <p className="m-0 max-w-[75ch] whitespace-pre-wrap break-words">{words}</p>
      ) : null}
      <p className="m-0 text-xs text-muted-foreground">{children}</p>
    </div>
  );
}

/** A screen that did not open: why, the tool's words, and another try. */
export function AppFailed({
  reason,
  words,
  onRetry,
  takeFocus = false,
}: {
  reason: string;
  words: string;
  onRetry: () => void;
  /** Focus was in what failed, and would fall to the page: it comes here instead, where it is. */
  takeFocus?: boolean;
}) {
  const retry = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (takeFocus) retry.current?.focus({ preventScroll: true });
  }, [takeFocus]);
  return (
    <div
      role="alert"
      className="space-y-2.5 bg-[color-mix(in_oklch,var(--destructive)_8%,var(--background))] p-4 text-sm"
    >
      <p className="m-0 flex gap-1.5 text-destructive">
        <X aria-hidden className="mt-0.5 size-4 shrink-0" />
        <span className="min-w-0 break-words">{reason}</span>
      </p>
      {words !== "" ? (
        <p className="m-0 max-w-[75ch] whitespace-pre-wrap break-words">
          What the tool said: {words}
        </p>
      ) : null}
      <Button ref={retry} variant="outline" size="sm" className="max-sm:h-11" onClick={onRetry}>
        <RotateCw aria-hidden />
        Try again
      </Button>
    </div>
  );
}

/** What the app called for the person, one quiet line each. */
export function AppCalls({ calls }: { calls: AppCalled[] }) {
  if (calls.length === 0) return null;
  return (
    <ul
      aria-label="What this app called"
      className="m-0 list-none space-y-0.5 p-0 text-xs text-muted-foreground"
    >
      {calls.map((c) => (
        <li key={c.seq} data-app-called={c.status} className="flex items-center gap-1.5">
          {c.status === "done" ? (
            <Check aria-hidden className="size-3.5 shrink-0" />
          ) : (
            <X aria-hidden className="size-3.5 shrink-0 text-destructive" />
          )}
          <span className="min-w-0 truncate">
            Called <span className="font-mono">{shownName(c.tool)}</span> ·{" "}
            {c.status === "done" ? "done" : "failed"}
          </span>
          <time dateTime={c.at} className="ml-auto shrink-0">
            {absoluteTime(c.at)}
          </time>
        </li>
      ))}
    </ul>
  );
}
