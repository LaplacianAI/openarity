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
  AppWindow,
  Check,
  Info,
  Maximize2,
  Minimize2,
  RotateCw,
  ShieldAlert,
  X,
} from "lucide-react";
import {
  type ReactNode,
  type Ref,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";

import { callSessionApp, getSessionAppPage } from "@/api";
import { ApiError } from "@/api/client";
import type { AppCSP, CallToolResult } from "@/api/types";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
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
/** The height an app is given before it says what it wants. */
const FIRST_HEIGHT = 180;
/** How long the proxy has to say it is ready before the app is said not to have opened. */
const OPEN_WITHIN = 10_000;
/** How many times a call the brain is pacing is tried, and the longest wait between. */
const PACED_TRIES = 8;
const LONGEST_WAIT = 30;

/** Each page's last height, so a page drawn again does not jump. */
const heights = new Map<string, number>();

/** How this conversation's apps may be used by the reader. */
export type Apps = {
  /** Where apps are framed from; null when this openarity shows none. */
  origin: string | null;
  teamId: string;
  sessionId: string;
  /** Who the reader is to the conversation has loaded. */
  known: boolean;
  /** The reader is the conversation's person, and may act through its apps. */
  mine: boolean;
  /** Who may, for anyone else to read. */
  owner: string | null;
  /** The reader may turn a server's apps on. */
  canTurnOn: boolean;
  /** Sends words as the reader's own message in this conversation. */
  send: (text: string) => Promise<void>;
};

/** The person's answer to a first call. */
type Consent = "once" | "conversation";

type Asking = {
  tool: string;
  args: Record<string, unknown>;
  answer: (c: Consent | null) => void;
};

export function AppView({ app, calls, apps }: { app: ShownApp; calls: AppCalled[]; apps: Apps }) {
  const page = useQuery({
    queryKey: ["app-page", apps.teamId, apps.sessionId, app.ref],
    queryFn: ({ signal }) => getSessionAppPage(apps.teamId, apps.sessionId, app.ref, signal),
    enabled: apps.origin !== null,
    // Kept by its hash: the same page for good.
    staleTime: Number.POSITIVE_INFINITY,
    gcTime: Number.POSITIVE_INFINITY,
    retry: false,
  });
  const words = wordsOf(app.result);
  // What the page asked when its event was written, as the brain kept it.
  const csp = page.data?.csp ?? app.csp;
  const domains = domainsOf(csp);

  let body: ReactNode;
  if (apps.origin === null) {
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
          {app.server}'s apps are off, or this screen is no longer kept, so this is what its tool
          said in words.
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
        origin={apps.origin}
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

/** The page, loaded: the frame, its bridge, and what the app asks the person. */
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
  apps: Apps;
  origin: string;
  html: string;
  csp: AppCSP | null;
  domains: string[];
  words: string;
}) {
  const frame = useRef<HTMLIFrameElement>(null);
  const figure = useRef<HTMLElement>(null);
  const fullscreenButton = useRef<HTMLButtonElement>(null);
  const [height, setHeight] = useState(() => heights.get(app.page) ?? FIRST_HEIGHT);
  const [mode, setMode] = useState<DisplayMode>("inline");
  const [opened, setOpened] = useState(false);
  const [failed, setFailed] = useState(false);
  // Each try is a frame of its own: a new key loads the proxy again.
  const [attempt, setAttempt] = useState(0);
  const [asking, setAsking] = useState<Asking | null>(null);
  const [link, setLink] = useState<{ url: string; answer: (open: boolean) => void } | null>(null);
  // One question to the person at a time: calls wait their turn here.
  const queue = useRef<Promise<unknown>>(Promise.resolve());
  const sending = useRef(false);

  // What the handlers read, kept current without rebuilding the bridge.
  const latest = useRef({ apps, app, mode });
  latest.current = { apps, app, mode };

  const context = useCallback(
    (m: DisplayMode): HostContext => ({
      theme: document.documentElement.classList.contains("dark") ? "dark" : "light",
      displayMode: m,
      availableDisplayModes: ["inline", "fullscreen"],
      containerDimensions: {
        maxHeight: m === "fullscreen" ? window.innerHeight : MAX_HEIGHT,
        width: figure.current?.clientWidth ?? 0,
      },
      locale: navigator.language,
      timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
      platform: "web",
      toolInfo: {
        id: app.toolCallId,
        tool: { name: app.tool, inputSchema: { type: "object" } },
      },
    }),
    [app.toolCallId, app.tool],
  );

  const ask = useCallback(
    (tool: string, args: Record<string, unknown>) =>
      new Promise<Consent | null>((resolve) => {
        const turn = queue.current.then(
          () =>
            new Promise<void>((done) => {
              setAsking({
                tool,
                args,
                answer: (c) => {
                  setAsking(null);
                  resolve(c);
                  done();
                },
              });
            }),
        );
        queue.current = turn;
      }),
    [],
  );

  // A new frame is a new app: the bridge starts again with it.
  // biome-ignore lint/correctness/useExhaustiveDependencies: attempt names the frame the bridge talks to
  const host = useMemo(
    () =>
      new AppHost(
        (m) => frame.current?.contentWindow?.postMessage(m, origin),
        {
          page: () => html,
          toolInput: () => latest.current.app.input,
          toolResult: () => latest.current.app.result,
          callTool: (name, args) => callFor(latest.current, name, args, ask),
          message: async (text) => {
            const { apps } = latest.current;
            if (!apps.known || !apps.mine || sending.current) return false;
            sending.current = true;
            try {
              await apps.send(text);
              return true;
            } catch {
              return false;
            } finally {
              sending.current = false;
            }
          },
          openLink: (url) =>
            new Promise<boolean>((resolve) => {
              setLink({ url, answer: resolve });
            }),
          resize: (h) => {
            const next = Math.max(48, Math.min(Math.ceil(h), MAX_HEIGHT));
            heights.set(app.page, next);
            setHeight(next);
          },
          displayMode: (m) => {
            setMode(m);
            return m;
          },
        },
        context("inline"),
      ),
    [origin, html, app.page, ask, context, attempt],
  );

  // The frame's messages, and nobody else's: its window, from the apps origin.
  useEffect(() => {
    const onMessage = (e: MessageEvent) => {
      if (e.source === null || e.source !== frame.current?.contentWindow || e.origin !== origin) {
        return;
      }
      const m = e.data as { method?: unknown } | null;
      if (
        m !== null &&
        typeof m === "object" &&
        m.method === "ui/notifications/sandbox-proxy-ready"
      ) {
        setOpened(true);
      }
      host.receive(e.data);
    };
    window.addEventListener("message", onMessage);
    return () => {
      window.removeEventListener("message", onMessage);
      host.teardown();
    };
  }, [host, origin]);

  // A proxy that never says it is ready did not open.
  useEffect(() => {
    if (opened) return;
    const t = window.setTimeout(() => setFailed(true), OPEN_WITHIN);
    return () => window.clearTimeout(t);
  }, [opened]);

  // Where it is drawn changes: its mode, the theme, the width.
  useEffect(() => {
    host.contextChanged(context(mode));
    const tell = () => host.contextChanged(context(latest.current.mode));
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
  }, [host, context, mode]);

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
    setFailed(false);
    setOpened(false);
    setAttempt((a) => a + 1);
  };

  const full = mode === "fullscreen";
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
        footer={
          apps.known && !apps.mine ? (
            <>
              You can look. Only {apps.owner ?? "the conversation's person"} can use it: what it
              asks to do from here is refused.
            </>
          ) : null
        }
      >
        {failed ? (
          <AppFailed
            reason={`${app.tool} did not open: the apps' address did not answer.`}
            words={words}
            onRetry={retry}
          />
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
      {asking ? (
        <AppConsent
          name={app.tool}
          server={app.server}
          tool={asking.tool}
          args={asking.args}
          onAnswer={asking.answer}
        />
      ) : null}
      <AppCalls calls={calls} />
      <OpenLink
        link={link?.url ?? null}
        onAnswer={(open) => {
          if (open && link) window.open(link.url, "_blank", "noopener,noreferrer");
          link?.answer(open);
          setLink(null);
        }}
      />
    </div>
  );
}

/**
 * A tool the app asked for, made for the person: asked about first when the
 * brain wants their yes, waited for while it paces the conversation, and
 * refused with why otherwise. The app hears a refusal as an error result.
 */
async function callFor(
  { apps, app }: { apps: Apps; app: ShownApp },
  name: string,
  args: Record<string, unknown>,
  ask: (tool: string, args: Record<string, unknown>) => Promise<Consent | null>,
): Promise<CallToolResult> {
  if (!apps.known) return errorResult("The dashboard is still checking who you are. Try again.");
  if (!apps.mine) {
    return errorResult(
      `Only ${apps.owner ?? "the conversation's person"} can use this app: calls from here are refused.`,
    );
  }
  let consent: Consent | undefined;
  for (let tries = 0; ; tries++) {
    try {
      return await callSessionApp(apps.teamId, apps.sessionId, app.ref, {
        name,
        arguments: args,
        ...(consent ? { consent } : {}),
      });
    } catch (err) {
      if (!(err instanceof ApiError)) throw err;
      if (err.status === 409 && err.message === "consent_required" && consent === undefined) {
        const yes = await ask(name, args);
        if (yes === null) return errorResult("You did not allow this call.");
        consent = yes;
        continue;
      }
      if (err.status === 429 && tries < PACED_TRIES) {
        const wait = Math.min(err.retryAfter ?? 1, LONGEST_WAIT);
        await new Promise((r) => setTimeout(r, wait * 1000));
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
  return (
    <figure
      ref={ref}
      aria-label={`${name}, an app from ${server}`}
      data-app={name}
      className={cn(
        "m-0 flex flex-col overflow-hidden bg-background shadow-[inset_0_0_0_1px_var(--sheet-edge)]",
        fullscreen ? "fixed inset-0 z-50" : "rounded-lg",
      )}
    >
      <div className="flex min-h-10 items-center gap-2 bg-card py-1 pr-1 pl-3 text-xs text-muted-foreground">
        <AppWindow aria-hidden className="size-4 shrink-0 text-foreground" />
        <figcaption className="min-w-0 truncate text-sm font-medium text-foreground">
          {name}
        </figcaption>
        <span className="min-w-0 truncate">from {server}</span>
        <span className="ml-auto flex shrink-0 items-center">
          <Button
            variant="ghost"
            size="icon"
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
    <div className="space-y-2.5 bg-[color-mix(in_oklch,var(--destructive)_8%,var(--background))] p-4 text-sm">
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

/** How many of a call's arguments are listed before the rest are counted. */
const SHOWN_ARGS = 6;
/** How much of one argument is shown. */
const ARG_CHARS = 160;

/**
 * The person's yes to the app's first call of a tool. Asked by the dashboard,
 * in its own words: the app names the tool and its arguments, nothing more.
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
  onAnswer: (c: Consent | null) => void;
}) {
  const [always, setAlways] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const titleId = useId();
  // The question is news: it is read, and focus waits on it rather than on a button.
  useEffect(() => {
    heading.current?.focus();
  }, []);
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
      <dl className="m-0 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5 text-xs">
        <dt className="text-muted-foreground">Tool</dt>
        <dd className="m-0 break-all font-mono">
          {server} · {tool}
        </dd>
        {entries.slice(0, SHOWN_ARGS).map(([k, v]) => (
          <ArgRow key={k} name={k} value={v} />
        ))}
      </dl>
      {entries.length > SHOWN_ARGS ? (
        <p className="m-0 text-xs text-muted-foreground">and {entries.length - SHOWN_ARGS} more</p>
      ) : null}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="outline" onClick={() => onAnswer(always ? "conversation" : "once")}>
          <Check aria-hidden />
          Allow
        </Button>
        <Button variant="outline" onClick={() => onAnswer(null)}>
          Don't allow
        </Button>
        <label className="flex min-h-9 items-center gap-2 text-xs text-muted-foreground">
          <input
            type="checkbox"
            checked={always}
            onChange={(e) => setAlways(e.target.checked)}
            className="size-4 accent-[var(--primary)]"
          />
          Allow its {tool} calls for the rest of this conversation
        </label>
      </div>
    </section>
  );
}

function ArgRow({ name, value }: { name: string; value: unknown }) {
  const text = typeof value === "string" ? value : (JSON.stringify(value) ?? String(value));
  return (
    <>
      <dt className="truncate text-muted-foreground" title={name}>
        {name}
      </dt>
      <dd className="m-0 break-words font-mono">
        {text.length > ARG_CHARS ? `${text.slice(0, ARG_CHARS)}…` : text}
      </dd>
    </>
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

/** A link the app asked to open, shown before it is. */
function OpenLink({ link, onAnswer }: { link: string | null; onAnswer: (open: boolean) => void }) {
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
          <DialogDescription>The app asked to open it in a new tab.</DialogDescription>
        </DialogHeader>
        <p className="m-0 break-all rounded-lg bg-card px-3 py-2 font-mono text-xs">{link}</p>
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
