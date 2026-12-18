/**
 * The session page with a tool's own screen (an MCP App) in it, for the page
 * tests: a fake brain, the app's frame and what the dashboard posts into it,
 * and the app's messages as a browser delivers them.
 */
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, vi } from "vitest";

import { setToken } from "@/api/token";
import { forgetHeights } from "@/components/app-view";
import { brain, feed, pageOf, type Seen, STAMP, showAt, TEAM, team } from "@/test/brain";

type SessionRoute = typeof import("@/routes/ui.sessions.$sessionId")["Route"];
let Route: SessionRoute | undefined;

/** The session page, loaded once for a file's tests: in its `beforeAll`, not as the file is read. */
export async function loadSessionPage() {
  ({ Route } = await import("@/routes/ui.sessions.$sessionId"));
  await pageOf(Route);
}

/** What each test leaves behind, taken away. */
export function resetApps() {
  vi.useRealTimers();
  forgetHeights();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
}

export const SID = "5e55a0b1-0000-4000-8000-000000000003";
export const RUN = "a1b2c3d4-0000-4000-8000-00000000000a";
export const REF = `${RUN}:4`;
export const ME = "user-me";
export const APPS = "https://apps.example.test";
export const PAGE = "a".repeat(64);
export const HTML = "<!doctype html><p>Desk planner</p>";
export const CALLS = `POST /teams/{id}/sessions/{sid}/apps/{ref}/calls`;

export const mine = {
  id: SID,
  channel_id: "dash",
  provider_ref: `${ME}:first`,
  kind: "direct",
  status: "active",
  started_at: STAMP,
  last_message_at: STAMP,
  user_id: ME,
  first_asked: "Desks for Thursday",
};

let seqs = 0;
export function sf(kind: string, data: Record<string, unknown>, at = STAMP): string {
  seqs += 1;
  return `id: ${seqs}\nevent: ${kind}\ndata: ${JSON.stringify({ at, ...data })}\n\n`;
}

/** A run that called the desk planner, which came with a screen. */
export function called(extra: Record<string, unknown> = {}): string[] {
  return [
    sf("run_started", { run_id: RUN, agent: "hub" }),
    sf("app", {
      run_id: RUN,
      tool_call_id: "call-1",
      agent: "hub",
      app: REF,
      server: "floorplan",
      tool: "plan_desks",
      page: PAGE,
      csp: { connectDomains: ["https://api.floorplan.test"] },
      input: { floor: 3 },
      result: { content: [{ type: "text", text: "Nine window desks are free." }] },
      ...extra,
    }),
    sf("run_finished", { run_id: RUN, status: "succeeded", output: "Picked six." }),
  ];
}

export function page(opts: {
  frames: string[];
  session?: Record<string, unknown>;
  origin?: string | null;
  can?: string[];
  routes?: Parameters<typeof brain>[0];
  channels?: { id: string; name: string; provider: string }[];
  /** Where the page is opened, past the session's own address: a link's query string. */
  query?: string;
}) {
  const f = feed();
  for (const x of opts.frames) f.push(x);
  const origin = opts.origin === undefined ? APPS : opts.origin;
  const seen = brain({
    ...team(opts.can ?? ["run:write"]),
    "GET /auth/config": {
      body: {
        environment: "development",
        dev_token_accepted: true,
        ...(origin ? { apps_origin: origin } : {}),
      },
    },
    "GET /whoami": { body: { id: ME, subject: "me" } },
    "GET /teams/{id}/channels": {
      body: { items: opts.channels ?? [{ id: "dash", name: "Dashboard", provider: "dashboard" }] },
    },
    "GET /teams/{id}/members": {
      body: {
        items: [{ user_id: "user-asha", subject: "asha", email: "asha@team.test", role: "member" }],
      },
    },
    "GET /teams/{id}/sessions/{sid}": { body: opts.session ?? mine },
    "GET /teams/{id}/sessions/{sid}/events": { stream: f.stream },
    "GET /teams/{id}/sessions/{sid}/attachments": { body: { items: [] } },
    "GET /teams/{id}/sessions/{sid}/runs": { body: { items: [] } },
    "GET /teams/{id}/sessions/{sid}/apps/{ref}/page": {
      body: { page: PAGE, html: HTML, csp: { connectDomains: ["https://api.floorplan.test"] } },
    },
    ...opts.routes,
  });
  if (Route === undefined) throw new Error("loadSessionPage first, in beforeAll");
  const router = showAt(`/ui/sessions/${SID}?${opts.query ?? "tab=messages"}`, [
    ["/ui/sessions/$sessionId", Route],
  ]);
  return { seen, push: f.push, router };
}

/** The app's frame, and what the dashboard posts into it. */
export async function frame() {
  const iframe = (await screen.findByTitle(
    "plan_desks, an app from floorplan",
  )) as HTMLIFrameElement;
  const win = iframe.contentWindow as Window;
  const posted: unknown[] = [];
  // As a browser does: a frame already taken out receives nothing.
  vi.spyOn(win, "postMessage").mockImplementation((m: unknown) => {
    if (iframe.isConnected) posted.push(m);
  });
  /** A message from the frame, as the browser delivers one: from its window and the apps origin. */
  const send = (
    data: unknown,
    from: { source?: MessageEventSource | null; origin?: string } = {},
  ) =>
    window.dispatchEvent(
      new MessageEvent("message", {
        data,
        origin: from.origin ?? APPS,
        source: from.source === undefined ? win : from.source,
      }),
    );
  return { iframe, win, posted, send };
}

/** The app, started: the page handed over and the app ready. */
export async function started() {
  const f = await frame();
  f.send({ jsonrpc: "2.0", method: "ui/notifications/sandbox-proxy-ready", params: {} });
  f.send({ jsonrpc: "2.0", method: "ui/notifications/initialized" });
  await waitFor(() => expect(f.posted).toHaveLength(3));
  f.posted.length = 0;
  return f;
}

/** Presses an answer once it counts: a question is read before it is answered. */
export async function press(where: HTMLElement, name: string) {
  const button = within(where).getByRole("button", { name });
  await waitFor(() => expect(button).toHaveAttribute("aria-disabled", "false"));
  await userEvent.click(button);
}

export const callsMade = (seen: Seen[]) =>
  seen
    .filter(
      (x) => x.method === "POST" && x.path === `/teams/${TEAM}/sessions/${SID}/apps/${REF}/calls`,
    )
    .map((x) => JSON.parse(String(x.body)) as Record<string, unknown>);

export const answerTo = (posted: unknown[], id: unknown) =>
  posted.find((m) => (m as { id?: unknown }).id === id) as
    | { result?: unknown; error?: unknown }
    | undefined;

export const call = (id: number, name = "reserve_desks", args: Record<string, unknown> = {}) => ({
  jsonrpc: "2.0",
  id,
  method: "tools/call",
  params: { name, arguments: args },
});
export const CONSENT = { status: 409, text: "consent_required" };
export const RESERVED = { body: { content: [{ type: "text", text: "Reserved." }] } };
export const consentRegion = () =>
  screen.findByRole("region", { name: "plan_desks wants to call a tool" });
