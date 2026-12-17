/**
 * A tool's own screen (an MCP App), framed in the conversation where its run
 * called it. The page runs on the apps origin, a host of its own, inside the
 * brain's proxy page; the dashboard talks to it only through postMessage, and
 * takes a message only from that frame's window and that origin. Everything
 * the frame sends is the app's (see lib/app-bridge.ts): what it asks to do,
 * the dashboard does itself (lib/use-app-bridge.ts), after asking the person
 * where it must.
 */
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useEffect, useRef, useState } from "react";

import { getSessionAppPage } from "@/api";
import { ApiError } from "@/api/client";
import type { AppCSP } from "@/api/types";
import {
  AppCalls,
  AppFailed,
  AppFigure,
  AppOpening,
  AppPaced,
  AppWords,
  AT_HOME_TEXT,
  appOffText,
  IN_WORDS_TEXT,
  NO_APPS_TEXT,
  notOpenedText,
  pacedText,
} from "@/components/app-chrome";
import { AppConsent, AppRefused, AppSay, OpenLink } from "@/components/app-questions";
import { type DisplayMode, domainsOf, proxyURL, wordsOf } from "@/lib/app-bridge";
import { FIRST_HEIGHT, HEIGHTS_KEPT, MAX_HEIGHT, MIN_HEIGHT, OPEN_WITHIN } from "@/lib/app-limits";
import { type QuestionQueue, useQuestions } from "@/lib/app-questions";
import type { AppCalled, ShownApp } from "@/lib/session-stream";
import {
  type AppAccess,
  type FrameEvents,
  hostContext,
  type Now,
  useAppBridge,
} from "@/lib/use-app-bridge";

export type { AppAccess } from "@/lib/use-app-bridge";

/** Each page's last height, so a page drawn again does not jump. */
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
 * person. The frame itself is a component of its own, one for each try and
 * each page, so its bridge lives exactly as long as it does.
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
  const fullscreenRef = useRef<HTMLButtonElement>(null);
  const [height, setHeight] = useState(() => heights.get(app.page) ?? FIRST_HEIGHT);
  const [mode, setMode] = useState<DisplayMode>("inline");
  const [failed, setFailed] = useState<false | { focus: boolean }>(false);
  // Each try is a frame of its own: a new key loads the proxy again.
  const [attempt, setAttempt] = useState(0);
  // The waits the brain asked for, each with how the person stops it.
  const pacedStops = useRef(new Set<() => void>());
  const [pacedCount, setPacedCount] = useState(0);
  const { queue, shown } = useQuestions();
  const asking = shown.question;
  // A frame that did not open ends full screen; a question is drawn inside it.
  const full = mode === "fullscreen" && failed === false;

  // Full screen ends with Escape, heard first, unless another layer is open
  // over it (the link dialog, the palette, a menu): that Escape is theirs.
  // Nothing behind it scrolls. Focus goes back to the button that opened it.
  useEffect(() => {
    if (!full) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented || layerOver(figure.current)) return;
      setMode("inline");
    };
    document.addEventListener("keydown", onKey, { capture: true });
    const held = [
      document.body,
      ...document.querySelectorAll<HTMLElement>("main, [data-scroller]"),
    ];
    const before = held.map((el) => el.style.overflow);
    for (const el of held) el.style.overflow = "hidden";
    return () => {
      document.removeEventListener("keydown", onKey, { capture: true });
      held.forEach((el, i) => {
        el.style.overflow = before[i] ?? "";
      });
      fullscreenRef.current?.focus();
    };
  }, [full]);

  // A question answered takes its focus with it: back to the app, where the
  // person was working, rather than to the page.
  const wasAsking = useRef(asking);
  useEffect(() => {
    const was = wasAsking.current;
    wasAsking.current = asking;
    if (was === null || asking !== null) return;
    if (document.activeElement === document.body || document.activeElement === null) {
      figure.current?.querySelector("iframe")?.focus();
    }
  }, [asking]);

  const on: FrameEvents = {
    failed: () => {
      // Focus in the frame would fall to the page: Try again takes it.
      const focus = figure.current?.contains(document.activeElement) ?? false;
      setFailed({ focus });
      // Another try opens inline, where the person pressed it.
      setMode("inline");
    },
    height: (px) => {
      const next = Math.max(MIN_HEIGHT, Math.min(Math.ceil(px), MAX_HEIGHT));
      rememberHeight(app.page, next);
      setHeight(next);
    },
    inline: () => setMode("inline"),
    paced: (stop) => {
      pacedStops.current.add(stop);
      setPacedCount(pacedStops.current.size);
      return () => {
        pacedStops.current.delete(stop);
        setPacedCount(pacedStops.current.size);
      };
    },
  };

  return (
    <div className="space-y-2">
      <AppFigure
        ref={figure}
        name={app.tool}
        server={app.server}
        domains={domains}
        fullscreen={full}
        fullscreenRef={fullscreenRef}
        onFullscreen={failed ? undefined : () => setMode(full ? "inline" : "fullscreen")}
        footer={apps.known && !apps.mine && apps.why !== "" ? apps.why : null}
        tray={
          <Asked
            app={app}
            shown={shown}
            queue={queue}
            pinned={full}
            pacedCount={pacedCount}
            onStopWaiting={() => {
              for (const stop of [...pacedStops.current]) stop();
            }}
          />
        }
      >
        {failed ? (
          <AppFailed
            reason={notOpenedText(app.tool)}
            words={words}
            takeFocus={failed.focus}
            onRetry={() => {
              setFailed(false);
              setAttempt((a) => a + 1);
            }}
          />
        ) : (
          <AppFrame
            key={`${attempt} ${app.page} ${proxyURL(origin, csp)}`}
            app={app}
            apps={apps}
            origin={origin}
            html={html}
            csp={csp}
            mode={full ? "fullscreen" : "inline"}
            height={height}
            queue={queue}
            on={on}
          />
        )}
      </AppFigure>
      {/* There before anything waits, so a screen reader hears it change. */}
      <p role="status" className="sr-only">
        {pacedCount > 0 ? pacedText(app.tool, pacedCount) : ""}
      </p>
      <AppCalls calls={calls} />
      <OpenLink
        link={shown.link}
        name={app.tool}
        server={app.server}
        onAnswer={(open) => queue.answerLink(open)}
      />
    </div>
  );
}

/** Whether another layer (a dialog, a menu, a popover) is open over the page, outside this app. */
function layerOver(figure: HTMLElement | null): boolean {
  return [
    ...document.querySelectorAll(
      '[role="dialog"], [role="alertdialog"], [role="menu"], [data-radix-popper-content-wrapper]',
    ),
  ].some((el) => !figure?.contains(el));
}

/** What the app asks the person, and what it was refused: one place, inline or full screen. */
function Asked({
  app,
  shown,
  queue,
  pinned,
  pacedCount,
  onStopWaiting,
}: {
  app: ShownApp;
  shown: ReturnType<typeof useQuestions>["shown"];
  queue: QuestionQueue;
  pinned: boolean;
  pacedCount: number;
  onStopWaiting: () => void;
}) {
  const asking = shown.question;
  return (
    <>
      {pacedCount > 0 ? (
        <AppPaced tool={app.tool} calls={pacedCount} onStop={onStopWaiting} />
      ) : null}
      {asking?.kind === "call" ? (
        <AppConsent
          key={asking.id}
          name={app.tool}
          server={app.server}
          tool={asking.tool}
          args={asking.args}
          pinned={pinned}
          onAnswer={(c) => queue.answerCall(c)}
        />
      ) : asking?.kind === "say" ? (
        <AppSay
          key={asking.id}
          name={app.tool}
          text={asking.text}
          pinned={pinned}
          onAnswer={(send) => queue.answerSay(send)}
        />
      ) : null}
      <AppRefused
        name={app.tool}
        tools={shown.refused}
        tooLarge={shown.tooLarge}
        onAskAgain={(tool) => queue.askAgain(tool)}
      />
    </>
  );
}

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
  queue,
  on,
}: {
  app: ShownApp;
  apps: AppAccess;
  origin: string;
  html: string;
  csp: AppCSP | null;
  mode: DisplayMode;
  height: number;
  queue: QuestionQueue;
  on: FrameEvents;
}) {
  const frame = useRef<HTMLIFrameElement>(null);
  const area = useRef<HTMLDivElement>(null);
  const [opened, setOpened] = useState(false);
  const latest = useRef<Now>({ app, apps, mode, queue, on });
  latest.current = { app, apps, mode, queue, on };
  const host = useAppBridge({ frame, area, origin, html, latest, onOpened: setOpened });

  // A proxy that never says it is ready did not open.
  useEffect(() => {
    if (opened) return;
    const t = window.setTimeout(() => latest.current.on.failed(), OPEN_WITHIN);
    return () => window.clearTimeout(t);
  }, [opened]);

  // Where it is drawn changes: its mode, the theme, its size (a question
  // drawn under it in full screen takes some of the window).
  useEffect(() => {
    const tell = () =>
      host.current?.contextChanged(hostContext(latest.current.app, mode, area.current));
    tell();
    const theme = new MutationObserver(tell);
    theme.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
    let frameId = 0;
    const size = new ResizeObserver(() => {
      cancelAnimationFrame(frameId);
      frameId = requestAnimationFrame(tell);
    });
    if (area.current) size.observe(area.current);
    return () => {
      theme.disconnect();
      size.disconnect();
      cancelAnimationFrame(frameId);
    };
  }, [host, mode]);

  const full = mode === "fullscreen";
  return (
    <div ref={area} className="relative" style={full ? { flex: 1 } : { height }}>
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
