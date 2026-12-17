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
import {
  type ReactNode,
  type RefObject,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";

import { getSessionAppPage } from "@/api";
import { ApiError } from "@/api/client";
import type { AppCSP } from "@/api/types";
import {
  AppCalls,
  AppFailed,
  AppFigure,
  AppOpening,
  AppWords,
  AT_HOME_TEXT,
  appOffText,
  IN_WORDS_TEXT,
  NO_APPS_TEXT,
  notOpenedText,
  pacedText,
} from "@/components/app-chrome";
import { AppConsent, AppRefused, AppSay, OpenLink, useQuestions } from "@/components/app-questions";
import {
  APP_DISPLAY_MODES,
  AppHost,
  type DisplayMode,
  domainsOf,
  type HostContext,
  proxyURL,
  shownText,
  wordsOf,
} from "@/lib/app-bridge";
import { type Caller, callFor } from "@/lib/app-calls";
import type { AppCalled, ShownApp } from "@/lib/session-stream";

/** The tallest an app is drawn in the conversation; past it, it scrolls inside. */
export const MAX_HEIGHT = 720;
/** The shortest: room for a line and its frame, whatever the app says. */
const MIN_HEIGHT = 48;
/** The height an app is given before it says what it wants. */
const FIRST_HEIGHT = 180;
/** How long the proxy has to say it is ready before the app is said not to have opened. */
export const OPEN_WITHIN = 10_000;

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
  const opening = <AppOpening name={app.tool} height={heights.get(app.page) ?? FIRST_HEIGHT} />;

  const unframed = (body: ReactNode) => (
    <div className="space-y-2">
      <AppFigure name={app.tool} server={app.server} domains={domains}>
        {body}
      </AppFigure>
      <AppCalls calls={calls} />
    </div>
  );

  if (apps.pending) return unframed(opening);
  if (apps.origin !== null && origin === null) {
    return unframed(<AppWords words={words}>{AT_HOME_TEXT}</AppWords>);
  }
  if (origin === null) return unframed(<AppWords words={words}>{NO_APPS_TEXT}</AppWords>);
  if (page.isPending) return unframed(opening);
  if (page.isError) {
    if (page.error instanceof ApiError && page.error.status === 404) {
      return unframed(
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
        </AppWords>,
      );
    }
    return unframed(
      <AppFailed
        reason={`${app.tool} did not open: ${page.error.message}`}
        words={words}
        onRetry={() => void page.refetch()}
      />,
    );
  }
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

/** A tool's screen where this page shows none: its words, under its name. */
export function AppInWords({ app }: { app: ShownApp }) {
  return (
    <AppFigure name={app.tool} server={app.server} domains={domainsOf(app.csp)}>
      <AppWords words={wordsOf(app.result)}>{IN_WORDS_TEXT}</AppWords>
    </AppFigure>
  );
}

/**
 * The page, loaded: its chrome, how it is drawn, and what it asks the
 * person. The frame itself is a component of its own, one for each try, so
 * its bridge lives exactly as long as it does.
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
  const figure = useRef<HTMLElement>(null);
  const fullscreenButton = useRef<HTMLButtonElement>(null);
  const [height, setHeight] = useState(() => heights.get(app.page) ?? FIRST_HEIGHT);
  const [mode, setMode] = useState<DisplayMode>("inline");
  const [failed, setFailed] = useState(false);
  // Each try is a frame of its own: a new key loads the proxy again.
  const [attempt, setAttempt] = useState(0);
  // How many of the app's calls are waiting while the brain paces them.
  const [paced, setPaced] = useState(0);
  const questions = useQuestions();
  const asking = questions.shown;
  // Full screen gives way to a question for the person and to a frame that
  // did not open: it would cover either.
  const full = mode === "fullscreen" && asking === null && !failed;

  const link = useRef(questions.link);
  link.current = questions.link;

  // Full screen ends with Escape, unless Escape is closing the link dialog
  // over it. The page under it does not scroll. Focus goes back to the button
  // that opened it; where a question or a failure took the screen, the button
  // is gone, and they take focus themselves.
  useEffect(() => {
    if (!full) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && link.current === null) setMode("inline");
    };
    document.addEventListener("keydown", onKey);
    const overflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      document.removeEventListener("keydown", onKey);
      document.body.style.overflow = overflow;
      fullscreenButton.current?.focus();
    };
  }, [full]);

  return (
    <div className="space-y-2">
      <AppFigure
        ref={figure}
        name={app.tool}
        server={app.server}
        domains={domains}
        fullscreen={full}
        fullscreenButton={fullscreenButton}
        onFullscreen={
          failed || asking !== null ? undefined : () => setMode(full ? "inline" : "fullscreen")
        }
        footer={apps.known && !apps.mine && apps.why !== "" ? apps.why : null}
      >
        {failed ? (
          <AppFailed
            reason={notOpenedText(app.tool)}
            words={words}
            onRetry={() => {
              setFailed(false);
              setAttempt((a) => a + 1);
            }}
          />
        ) : (
          <AppFrame
            key={attempt}
            app={app}
            apps={apps}
            origin={origin}
            html={html}
            csp={csp}
            mode={full ? "fullscreen" : "inline"}
            height={height}
            figure={figure}
            ask={questions.ask}
            onFailed={() => {
              setFailed(true);
              setMode("inline");
            }}
            onHeight={setHeight}
            onInline={() => setMode("inline")}
            onPaced={(waiting) => setPaced((n) => n + (waiting ? 1 : -1))}
          />
        )}
      </AppFigure>
      {paced > 0 ? (
        <p role="status" className="m-0 text-xs text-muted-foreground">
          {pacedText(app.tool)}
        </p>
      ) : null}
      {asking?.kind === "call" ? (
        <AppConsent
          key={asking.id}
          name={app.tool}
          server={app.server}
          tool={asking.tool}
          args={asking.args}
          onAnswer={questions.answer.call}
        />
      ) : asking?.kind === "say" ? (
        <AppSay
          key={asking.id}
          name={app.tool}
          text={asking.text}
          onAnswer={questions.answer.say}
        />
      ) : null}
      <AppRefused tools={questions.refused} />
      <AppCalls calls={calls} />
      <OpenLink
        link={questions.link}
        name={app.tool}
        server={app.server}
        onAnswer={questions.answer.link}
      />
    </div>
  );
}

type Ask = ReturnType<typeof useQuestions>["ask"];

/**
 * One frame of the app and its bridge, made together and ended together: on
 * the way out the app is told to tear down, its calls stop, and what it was
 * asking the person is answered no.
 */
function AppFrame({
  app,
  apps,
  origin,
  html,
  csp,
  mode,
  height,
  figure,
  ask,
  onFailed,
  onHeight,
  onInline,
  onPaced,
}: {
  app: ShownApp;
  apps: AppAccess;
  origin: string;
  html: string;
  csp: AppCSP | null;
  mode: DisplayMode;
  height: number;
  figure: RefObject<HTMLElement | null>;
  ask: Ask;
  onFailed: () => void;
  onHeight: (h: number) => void;
  onInline: () => void;
  onPaced: (waiting: boolean) => void;
}) {
  const frame = useRef<HTMLIFrameElement>(null);
  const host = useRef<AppHost | null>(null);
  const [opened, setOpened] = useState(false);
  const sending = useRef(false);

  // What the bridge reads, kept current without making it again.
  const latest = useRef({ app, apps, mode, ask, onFailed, onHeight, onInline, onPaced });
  latest.current = { app, apps, mode, ask, onFailed, onHeight, onInline, onPaced };

  // The bridge, made with the frame. A layout effect, so that when the frame
  // goes its teardown reaches it before React takes it out.
  useLayoutEffect(() => {
    const win = frame.current?.contentWindow ?? null;
    if (win === null) return;
    const stop = new AbortController();
    const now = () => latest.current;
    const may = () => now().apps.known && now().apps.mine;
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
        toolInput: () => now().app.input,
        toolResult: () => now().app.result,
        callTool: (name, args) =>
          callFor(() => callerOf(now()), name, args, {
            ask: (tool, a) => now().ask.call(tool, a),
            signal: stop.signal,
            paced: (waiting) => now().onPaced(waiting),
          }),
        message: async (text) => {
          if (!may() || sending.current) return false;
          sending.current = true;
          try {
            if (!(await now().ask.say(text))) return false;
            // Asked a while: still theirs, and still here, to send.
            if (stop.signal.aborted || !may()) return false;
            // What was shown is what is sent: nothing hidden in it reaches the agent.
            await now().apps.send(shownText(text));
            return true;
          } catch {
            return false;
          } finally {
            sending.current = false;
          }
        },
        openLink: async (url) => {
          if (!may()) return false;
          const open = await now().ask.openLink(url);
          if (open && !stop.signal.aborted) window.open(url, "_blank", "noopener,noreferrer");
          return open;
        },
        resize: (px) => {
          const next = Math.max(MIN_HEIGHT, Math.min(Math.ceil(px), MAX_HEIGHT));
          rememberHeight(now().app.page, next);
          now().onHeight(next);
        },
        inline: () => now().onInline(),
      },
      hostContext(now().app, now().mode, figure.current),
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
      now().ask.clear();
      host.current = null;
    };
  }, [origin, html, figure]);

  // A proxy that never says it is ready did not open.
  useEffect(() => {
    if (opened) return;
    const t = window.setTimeout(() => latest.current.onFailed(), OPEN_WITHIN);
    return () => window.clearTimeout(t);
  }, [opened]);

  // Where it is drawn changes: its mode, the theme, the width.
  useEffect(() => {
    const h = host.current;
    if (h === null) return;
    const tell = () => h.contextChanged(hostContext(latest.current.app, mode, figure.current));
    tell();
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
  }, [mode, figure]);

  const full = mode === "fullscreen";
  return (
    <div className="relative" style={full ? { flex: 1 } : { height }}>
      <iframe
        ref={frame}
        title={`${app.tool}, an app from ${app.server}`}
        src={proxyURL(origin, csp)}
        // The proxy's own frame for the page keeps these; the proxy itself
        // needs no more than a script and its own origin.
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
  );
}

/** Who calls, as the app's calls read it each time. */
function callerOf({ apps, app }: { apps: AppAccess; app: ShownApp }): Caller {
  return {
    teamId: apps.teamId,
    sessionId: apps.sessionId,
    ref: app.ref,
    may: apps.known && apps.mine,
    why: apps.known ? apps.why : "",
  };
}

/** Where the app is drawn, as it is told. */
function hostContext(app: ShownApp, mode: DisplayMode, figure: HTMLElement | null): HostContext {
  return {
    theme: document.documentElement.classList.contains("dark") ? "dark" : "light",
    displayMode: mode,
    availableDisplayModes: APP_DISPLAY_MODES,
    containerDimensions: {
      maxHeight: mode === "fullscreen" ? window.innerHeight : MAX_HEIGHT,
      width: figure?.clientWidth ?? 0,
    },
    locale: navigator.language,
    timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    platform: "web",
    toolInfo: { id: app.toolCallId, tool: { name: app.tool, inputSchema: { type: "object" } } },
  };
}
