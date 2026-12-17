/**
 * A tool's own screen (an MCP App), framed in the conversation where its run
 * called it. The page runs on the apps origin, a host of its own, inside the
 * brain's proxy page; the dashboard talks to it only through postMessage, and
 * takes a message only from that frame's window and that origin. Everything
 * the frame sends is the app's (see lib/app-bridge.ts): what it asks to do,
 * the dashboard does itself, after asking the person where it must.
 */
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { AppWindow, Check, Info, Maximize2, Minimize2, RotateCw, X } from "lucide-react";
import {
  type ReactNode,
  type Ref,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";

import { callSessionApp, getSessionAppPage } from "@/api";
import { ApiError } from "@/api/client";
import type { AppCSP, CallToolResult } from "@/api/types";
import {
  AppConsent,
  AppSay,
  type CallAnswer,
  type Consent,
  OpenLink,
  useQuestions,
} from "@/components/app-questions";
import { Button } from "@/components/ui/button";
import {
  APP_DISPLAY_MODES,
  AppHost,
  type DisplayMode,
  domainsOf,
  errorResult,
  type HostContext,
  proxyURL,
  wordsOf,
} from "@/lib/app-bridge";
import { absoluteTime } from "@/lib/format";
import type { AppCalled, ShownApp } from "@/lib/session-stream";
import { cn } from "@/lib/utils";

/** The tallest an app is drawn in the conversation; past it, it scrolls inside. */
export const MAX_HEIGHT = 720;
/** The shortest: room for a line and its frame, whatever the app says. */
const MIN_HEIGHT = 48;
/** The height an app is given before it says what it wants. */
const FIRST_HEIGHT = 180;
/** How long the proxy has to say it is ready before the app is said not to have opened. */
export const OPEN_WITHIN = 10_000;
/** How many times a call the brain is pacing is tried again, and the longest wait between, in seconds. */
export const PACED_TRIES = 8;
const LONGEST_WAIT = 30;
/** What the brain answers a first call the person has not said yes to (409, as text). */
const CONSENT_REQUIRED = "consent_required";

/** How many pages' heights are remembered, so a page drawn again does not jump. */
const HEIGHTS_KEPT = 200;
const heights = new Map<string, number>();

function rememberHeight(page: string, h: number) {
  // Newest last: the oldest goes first once there are too many.
  heights.delete(page);
  heights.set(page, h);
  if (heights.size > HEIGHTS_KEPT) {
    const oldest = heights.keys().next().value;
    if (oldest !== undefined) heights.delete(oldest);
  }
}

/** For tests: forget every remembered height. */
export function forgetHeights() {
  heights.clear();
}

/** How this conversation's apps may be used by the reader. */
export type AppAccess = {
  /** Where apps are framed from is still loading. */
  pending: boolean;
  /** Where apps are framed from; null when this openarity shows none. */
  origin: string | null;
  teamId: string;
  sessionId: string;
  /** Who the reader is to the conversation has loaded. */
  known: boolean;
  /** The reader is the conversation's person, in their own dashboard conversation, and may act through its apps. */
  mine: boolean;
  /** Why the reader may only look, once known; "" when they may use it. */
  why: string;
  /** The reader may turn a server's apps on. */
  canTurnOn: boolean;
  /** Sends words as the reader's own message in this conversation. */
  send: (text: string) => Promise<void>;
};

/**
 * Whether apps are framed from the dashboard's own origin. The proxy's frame
 * keeps its own origin, so there it could read the dashboard's session: such
 * an openarity is treated as showing no apps.
 */
export function framedAtHome(origin: string): boolean {
  try {
    return new URL(origin).origin === window.location.origin;
  } catch {
    return true;
  }
}

export function AppView({
  app,
  calls,
  apps,
}: {
  app: ShownApp;
  calls: AppCalled[];
  apps: AppAccess;
}) {
  const origin = apps.origin !== null && !framedAtHome(apps.origin) ? apps.origin : null;
  const page = useQuery({
    queryKey: ["app-page", apps.teamId, apps.sessionId, app.ref],
    queryFn: ({ signal }) => getSessionAppPage(apps.teamId, apps.sessionId, app.ref, signal),
    enabled: !apps.pending && origin !== null,
    // Kept by its hash, so never stale; let go a while after its frame is gone.
    staleTime: Number.POSITIVE_INFINITY,
    retry: false,
  });
  const words = wordsOf(app.result);
  // What the page asked when its event was written, as the brain kept it.
  const csp = page.data?.csp ?? app.csp;
  const domains = domainsOf(csp);

  let body: ReactNode;
  if (apps.pending) {
    body = <AppOpening name={app.tool} height={heights.get(app.page) ?? FIRST_HEIGHT} />;
  } else if (apps.origin !== null && origin === null) {
    body = (
      <AppWords words={words}>
        This openarity's apps address is the dashboard's own, where an app is not kept apart, so
        this is what the tool said in words.
      </AppWords>
    );
  } else if (origin === null) {
    body = (
      <AppWords words={words}>
        This openarity does not show apps, so this is what the tool said in words.
      </AppWords>
    );
  } else if (page.isPending) {
    body = <AppOpening name={app.tool} height={heights.get(app.page) ?? FIRST_HEIGHT} />;
  } else if (page.isError) {
    body =
      page.error instanceof ApiError && page.error.status === 404 ? (
        <AppWords words={words}>
          {appOffText(app.server)}
          {apps.canTurnOn ? (
            <>
              {" "}
              <Link to="/ui/servers" className="text-primary underline-offset-2 hover:underline">
                Turn apps on in MCP servers
              </Link>
              .
            </>
          ) : null}
        </AppWords>
      ) : (
        <AppFailed
          reason={`${app.tool} did not open: ${page.error.message}`}
          words={words}
          onRetry={() => void page.refetch()}
        />
      );
  } else {
    return (
      <Framed
        app={app}
        calls={calls}
        apps={apps}
        origin={origin}
        html={page.data.html}
        csp={csp}
        domains={domains}
        words={words}
      />
    );
  }

  return (
    <div className="space-y-2">
      <AppFigure name={app.tool} server={app.server} domains={domains}>
        {body}
      </AppFigure>
      <AppCalls calls={calls} />
    </div>
  );
}

/** Why a screen whose page the brain does not have is the tool's words. */
export function appOffText(server: string): string {
  return `${server}'s apps are off, or this screen is no longer kept, so this is what its tool said in words.`;
}

/** Why a screen that did not open is the tool's words. */
export function notOpenedText(tool: string): string {
  return `${tool} did not open: the apps' address did not answer.`;
}

/** A tool's screen where this page shows none: its words, under its name. */
export function AppInWords({ app }: { app: ShownApp }) {
  return (
    <AppFigure name={app.tool} server={app.server} domains={domainsOf(app.csp)}>
      <AppWords words={wordsOf(app.result)}>
        This screen opens in its conversation, so this is what the tool said in words.
      </AppWords>
    </AppFigure>
  );
}

/**
 * The page, loaded: the frame, its bridge, and what the app asks the person.
 * Each frame (a first load, or another try) has a bridge of its own, made
 * when the frame is and ended with it: told to tear down, its calls stopped,
 * and what it was asking the person answered no.
 */
function Framed({
  app,
  calls,
  apps,
  origin,
  html,
  csp,
  domains,
  words,
}: {
  app: ShownApp;
  calls: AppCalled[];
  apps: AppAccess;
  origin: string;
  html: string;
  csp: AppCSP | null;
  domains: string[];
  words: string;
}) {
  const frame = useRef<HTMLIFrameElement>(null);
  const figure = useRef<HTMLElement>(null);
  const fullscreenButton = useRef<HTMLButtonElement>(null);
  const host = useRef<AppHost | null>(null);
  const [height, setHeight] = useState(() => heights.get(app.page) ?? FIRST_HEIGHT);
  const [mode, setMode] = useState<DisplayMode>("inline");
  const [opened, setOpened] = useState(false);
  const [failed, setFailed] = useState(false);
  // Each try is a frame of its own: a new key loads the proxy again.
  const [attempt, setAttempt] = useState(0);
  const questions = useQuestions();
  const { askCall, askSay, askLink, clear } = questions;
  const sending = useRef(false);

  // What the handlers read, kept current without making the bridge again.
  const latest = useRef({ apps, app, mode });
  latest.current = { apps, app, mode };

  const context = useCallback(
    (m: DisplayMode): HostContext => ({
      theme: document.documentElement.classList.contains("dark") ? "dark" : "light",
      displayMode: m,
      availableDisplayModes: APP_DISPLAY_MODES,
      containerDimensions: {
        maxHeight: m === "fullscreen" ? window.innerHeight : MAX_HEIGHT,
        width: figure.current?.clientWidth ?? 0,
      },
      locale: navigator.language,
      timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
      platform: "web",
      toolInfo: {
        id: latest.current.app.toolCallId,
        tool: { name: latest.current.app.tool, inputSchema: { type: "object" } },
      },
    }),
    [],
  );

  // The frame's bridge, for as long as that frame is there. A layout effect,
  // so that when the whole app goes its teardown reaches the frame before the
  // frame is taken out; another try and a frame that did not open say it first.
  // biome-ignore lint/correctness/useExhaustiveDependencies: attempt and failed name the frame the bridge talks to
  useLayoutEffect(() => {
    const win = frame.current?.contentWindow ?? null;
    if (win === null) return;
    const stop = new AbortController();
    const h = new AppHost(
      (m) => {
        // A frame already gone takes nothing.
        try {
          win.postMessage(m, origin);
        } catch {}
      },
      {
        page: () => {
          setOpened(true);
          return html;
        },
        toolInput: () => latest.current.app.input,
        toolResult: () => latest.current.app.result,
        callTool: (name, args) => callFor(latest.current, name, args, askCall, stop.signal),
        message: async (text) => {
          if (!mayAct(latest.current.apps) || sending.current) return false;
          sending.current = true;
          try {
            if (!(await askSay(text))) return false;
            // Asked a while: still theirs, and still here, to send.
            if (stop.signal.aborted || !mayAct(latest.current.apps)) return false;
            await latest.current.apps.send(text);
            return true;
          } catch {
            return false;
          } finally {
            sending.current = false;
          }
        },
        openLink: async (url) => {
          if (!mayAct(latest.current.apps)) return false;
          const open = await askLink(url);
          if (open && !stop.signal.aborted) window.open(url, "_blank", "noopener,noreferrer");
          return open;
        },
        resize: (px) => {
          const next = Math.max(MIN_HEIGHT, Math.min(Math.ceil(px), MAX_HEIGHT));
          rememberHeight(latest.current.app.page, next);
          setHeight(next);
        },
        inline: () => setMode("inline"),
      },
      context(latest.current.mode),
    );
    host.current = h;
    // The frame's messages, and nobody else's: its window, from the apps origin.
    const onMessage = (e: MessageEvent) => {
      if (e.source === null || e.source !== win || e.origin !== origin) return;
      h.receive(e.data);
    };
    window.addEventListener("message", onMessage);
    return () => {
      window.removeEventListener("message", onMessage);
      h.teardown();
      stop.abort();
      clear();
      if (host.current === h) host.current = null;
    };
  }, [origin, html, attempt, failed, askCall, askSay, askLink, clear, context]);

  // A proxy that never says it is ready did not open: for each frame, its own
  // wait, started again when another try clears the failure.
  useEffect(() => {
    if (opened || failed) return;
    const t = window.setTimeout(() => {
      host.current?.teardown();
      setFailed(true);
      // The way out of full screen goes with the frame.
      setMode("inline");
    }, OPEN_WITHIN);
    return () => window.clearTimeout(t);
  }, [opened, failed]);

  // A question for the person is drawn under the frame: full screen gives way to it.
  useEffect(() => {
    if (questions.shown !== null) setMode("inline");
  }, [questions.shown]);

  // Where it is drawn changes: its mode, the theme, the width.
  // biome-ignore lint/correctness/useExhaustiveDependencies: attempt and failed name the bridge to tell
  useEffect(() => {
    const h = host.current;
    if (h === null) return;
    h.contextChanged(context(mode));
    const tell = () => h.contextChanged(context(latest.current.mode));
    const theme = new MutationObserver(tell);
    theme.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
    let frameId = 0;
    const width = new ResizeObserver(() => {
      cancelAnimationFrame(frameId);
      frameId = requestAnimationFrame(tell);
    });
    if (figure.current) width.observe(figure.current);
    return () => {
      theme.disconnect();
      width.disconnect();
      cancelAnimationFrame(frameId);
    };
  }, [context, mode, attempt, failed]);

  // Full screen ends with Escape, and focus goes back to where it began.
  useEffect(() => {
    if (mode !== "fullscreen") return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setMode("inline");
    };
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
      fullscreenButton.current?.focus();
    };
  }, [mode]);

  const retry = () => {
    host.current?.teardown();
    setFailed(false);
    setOpened(false);
    setAttempt((a) => a + 1);
  };

  const full = mode === "fullscreen";
  const asking = questions.shown;
  return (
    <div className="space-y-2">
      <AppFigure
        ref={figure}
        name={app.tool}
        server={app.server}
        domains={domains}
        fullscreen={full}
        fullscreenButton={fullscreenButton}
        onFullscreen={failed ? undefined : () => setMode(full ? "inline" : "fullscreen")}
        footer={apps.known && !apps.mine && apps.why !== "" ? apps.why : null}
      >
        {failed ? (
          <AppFailed reason={notOpenedText(app.tool)} words={words} onRetry={retry} />
        ) : (
          <div className="relative" style={full ? { flex: 1 } : { height }}>
            <iframe
              key={attempt}
              ref={frame}
              title={`${app.tool}, an app from ${app.server}`}
              src={proxyURL(origin, csp)}
              // The proxy's own frame for the page keeps these; the proxy
              // itself needs no more than a script and its own origin.
              sandbox="allow-scripts allow-same-origin"
              allow=""
              referrerPolicy="no-referrer"
              className="block size-full border-0 bg-background"
            />
            {!opened ? (
              <div className="absolute inset-0 bg-background">
                <AppOpening name={app.tool} height={full ? undefined : height} />
              </div>
            ) : null}
          </div>
        )}
      </AppFigure>
      {asking?.kind === "call" ? (
        <AppConsent
          key={asking.id}
          name={app.tool}
          server={app.server}
          tool={asking.tool}
          args={asking.args}
          onAnswer={questions.answerCall}
        />
      ) : asking?.kind === "say" ? (
        <AppSay key={asking.id} name={app.tool} text={asking.text} onAnswer={questions.answerSay} />
      ) : null}
      <AppCalls calls={calls} />
      <OpenLink
        link={questions.link}
        name={app.tool}
        server={app.server}
        onAnswer={questions.answerLink}
      />
    </div>
  );
}

/** The reader may act through the app: known, and theirs. */
function mayAct(apps: AppAccess): boolean {
  return apps.known && apps.mine;
}

/** Waits a number of seconds, or until stopped. */
function pause(seconds: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const t = setTimeout(done, seconds * 1000);
    function done() {
      clearTimeout(t);
      signal.removeEventListener("abort", done);
      resolve();
    }
    signal.addEventListener("abort", done);
  });
}

/**
 * A tool the app asked for, made for the person: asked about first when the
 * brain wants their yes, waited for while it paces the conversation, and
 * refused with why otherwise. The app hears a refusal as an error result.
 * Stopped with its frame: nothing is sent for an app that is gone.
 */
async function callFor(
  { apps, app }: { apps: AppAccess; app: ShownApp },
  name: string,
  args: Record<string, unknown>,
  ask: (tool: string, args: Record<string, unknown>) => Promise<CallAnswer>,
  signal: AbortSignal,
): Promise<CallToolResult> {
  if (!apps.known) return errorResult("The dashboard is still checking who you are. Try again.");
  if (!apps.mine) return errorResult(apps.why || "Calls from here are refused.");
  const gone = () => errorResult("The app was closed.");
  let consent: Consent | undefined;
  for (let paced = 0; ; ) {
    if (signal.aborted) return gone();
    try {
      return await callSessionApp(
        apps.teamId,
        apps.sessionId,
        app.ref,
        { name, arguments: args, ...(consent ? { consent } : {}) },
        signal,
      );
    } catch (err) {
      if (signal.aborted) return gone();
      if (!(err instanceof ApiError)) return errorResult("The call did not reach openarity.");
      if (err.status === 409 && err.message === CONSENT_REQUIRED) {
        // Asked once a call: a yes the brain still wants again is not asked twice.
        if (consent !== undefined) return errorResult("The call still needs your yes.");
        const answer = await ask(name, args);
        if (answer === "busy") return errorResult("Too many questions are waiting. Try again.");
        if (answer === "no") return errorResult("You did not allow this call.");
        consent = answer;
        continue;
      }
      if (err.status === 429 && paced < PACED_TRIES) {
        paced++;
        await pause(Math.min(err.retryAfter ?? 1, LONGEST_WAIT), signal);
        continue;
      }
      return errorResult(err.message);
    }
  }
}

/** The app's chrome: its name, its server, what it may reach, and full screen. */
export function AppFigure({
  ref,
  name,
  server,
  domains,
  fullscreen = false,
  fullscreenButton,
  onFullscreen,
  footer,
  children,
}: {
  ref?: Ref<HTMLElement>;
  name: string;
  server: string;
  domains: string[];
  fullscreen?: boolean;
  fullscreenButton?: Ref<HTMLButtonElement>;
  onFullscreen?: () => void;
  footer?: ReactNode;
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
        fullscreen ? "fixed inset-0 z-50" : "rounded-lg",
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
              ref={fullscreenButton}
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
}: {
  reason: string;
  words: string;
  onRetry: () => void;
}) {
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
      <Button variant="outline" size="sm" onClick={onRetry}>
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
            Called <span className="font-mono">{c.tool}</span> ·{" "}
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
