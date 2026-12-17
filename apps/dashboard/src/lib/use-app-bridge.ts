/**
 * The bridge between the dashboard and one frame of a tool's own screen (an
 * MCP App): made with the frame and ended with it. Everything the frame sends
 * is the app's (see app-bridge.ts); what it asks to do, the dashboard does
 * itself, for the conversation's person alone, after asking them where it
 * must, and as things stand when it does.
 */
import { type RefObject, useLayoutEffect, useRef } from "react";
import { APP_DISPLAY_MODES, AppHost, type DisplayMode, type HostContext } from "@/lib/app-bridge";
import { type Caller, callFor } from "@/lib/app-calls";
import { MAX_HEIGHT } from "@/lib/app-limits";
import type { QuestionQueue } from "@/lib/app-questions";
import type { ShownApp } from "@/lib/session-stream";
import { shownText } from "@/lib/shown-text";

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

/** What a frame tells the screen around it. */
export type FrameEvents = {
  /** It did not open. */
  failed: () => void;
  /** The height its content wants, as the app said it. */
  height: (px: number) => void;
  /** The app asked to be drawn inline. */
  inline: () => void;
  /** A wait the brain asked for started, with how the person stops it; the result ends it. */
  paced: (stop: () => void) => () => void;
};

/** What the bridge reads as it stands now, without being made again. */
export type Now = {
  app: ShownApp;
  apps: AppAccess;
  mode: DisplayMode;
  queue: QuestionQueue;
  on: FrameEvents;
};

/**
 * The bridge to one frame. A layout effect, so that when the frame goes its
 * teardown is posted before React takes it out: best effort, since a frame
 * removed in the same task may never read it.
 */
export function useAppBridge({
  frame,
  area,
  origin,
  html,
  latest,
  onOpened,
}: {
  frame: RefObject<HTMLIFrameElement | null>;
  /** Where the frame is drawn, for its size. */
  area: RefObject<HTMLElement | null>;
  origin: string;
  html: string;
  latest: RefObject<Now>;
  onOpened: (opened: boolean) => void;
}): RefObject<AppHost | null> {
  const host = useRef<AppHost | null>(null);
  const sending = useRef(false);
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
          onOpened(true);
          return html;
        },
        toolInput: () => now().app.input,
        toolResult: () => now().app.result,
        callTool: (name, args) =>
          callFor(() => callerOf(now()), name, args, {
            ask: (tool, a) => now().queue.call(tool, a),
            signal: stop.signal,
            paced: (stopWait) => now().on.paced(stopWait),
            tooLarge: (tool) => now().queue.wasTooLarge(tool),
          }),
        message: async (text) => {
          if (!may() || sending.current) return false;
          sending.current = true;
          try {
            if (!(await now().queue.say(text))) return false;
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
          const open = await now().queue.openLink(url);
          if (open && !stop.signal.aborted) window.open(url, "_blank", "noopener,noreferrer");
          return open;
        },
        resize: (px) => now().on.height(px),
        inline: () => now().on.inline(),
      },
      hostContext(now().app, now().mode, area.current),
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
      now().queue.clear();
      host.current = null;
    };
  }, [frame, area, origin, html, latest, onOpened]);
  return host;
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

/**
 * Where the app is drawn, as it is told: in full screen, as tall as the room
 * its frame has (the window, less what is drawn under it); inline, up to the
 * tallest the conversation draws.
 */
export function hostContext(
  app: ShownApp,
  mode: DisplayMode,
  area: HTMLElement | null,
): HostContext {
  return {
    theme: document.documentElement.classList.contains("dark") ? "dark" : "light",
    displayMode: mode,
    availableDisplayModes: APP_DISPLAY_MODES,
    containerDimensions: {
      maxHeight: mode === "fullscreen" ? area?.clientHeight || window.innerHeight : MAX_HEIGHT,
      width: area?.clientWidth ?? 0,
    },
    locale: navigator.language,
    timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    platform: "web",
    toolInfo: { id: app.toolCallId, tool: { name: app.tool, inputSchema: { type: "object" } } },
  };
}
