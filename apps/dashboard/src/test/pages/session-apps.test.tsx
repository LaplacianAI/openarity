/**
 * A tool's own screen (an MCP App) in a conversation: framed from the apps
 * origin through the brain's proxy, its messages taken from that frame alone,
 * and what it asks to do done by the dashboard, after asking the person.
 */
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import { brain, feed, pageOf, type Seen, STAMP, showAt, TEAM, team } from "@/test/brain";

const { Route } = await import("@/routes/ui.sessions.$sessionId");
await pageOf(Route);

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
});

const SID = "5e55a0b1-0000-4000-8000-000000000003";
const RUN = "a1b2c3d4-0000-4000-8000-00000000000a";
const REF = `${RUN}:4`;
const ME = "user-me";
const APPS = "https://apps.example.test";
const PAGE = "a".repeat(64);
const HTML = "<!doctype html><p>Desk planner</p>";
const CALLS = `POST /teams/{id}/sessions/{sid}/apps/{ref}/calls`;

const mine = {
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
function sf(kind: string, data: Record<string, unknown>, at = STAMP): string {
  seqs += 1;
  return `id: ${seqs}\nevent: ${kind}\ndata: ${JSON.stringify({ at, ...data })}\n\n`;
}

/** A run that called the desk planner, which came with a screen. */
function called(extra: Record<string, unknown> = {}): string[] {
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

function page(opts: {
  frames: string[];
  session?: Record<string, unknown>;
  origin?: string | null;
  can?: string[];
  routes?: Parameters<typeof brain>[0];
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
      body: { items: [{ id: "dash", name: "Dashboard", provider: "dashboard" }] },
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
  showAt(`/ui/sessions/${SID}?tab=messages`, [["/ui/sessions/$sessionId", Route]]);
  return { seen, push: f.push };
}

/** The app's frame, and what the dashboard posts into it. */
async function frame() {
  const iframe = (await screen.findByTitle(
    "plan_desks, an app from floorplan",
  )) as HTMLIFrameElement;
  const win = iframe.contentWindow as Window;
  const posted: unknown[] = [];
  vi.spyOn(win, "postMessage").mockImplementation((m: unknown) => {
    posted.push(m);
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
async function started() {
  const f = await frame();
  f.send({ jsonrpc: "2.0", method: "ui/notifications/sandbox-proxy-ready", params: {} });
  f.send({ jsonrpc: "2.0", method: "ui/notifications/initialized" });
  await waitFor(() => expect(f.posted).toHaveLength(3));
  f.posted.length = 0;
  return f;
}

const callsMade = (seen: Seen[]) =>
  seen
    .filter(
      (x) => x.method === "POST" && x.path === `/teams/${TEAM}/sessions/${SID}/apps/${REF}/calls`,
    )
    .map((x) => JSON.parse(String(x.body)) as Record<string, unknown>);

const answerTo = (posted: unknown[], id: unknown) =>
  posted.find((m) => (m as { id?: unknown }).id === id) as
    | { result?: unknown; error?: unknown }
    | undefined;

describe("a tool's own screen", () => {
  it("frames the page through the proxy, asking for what it declared, and hands it over when the proxy is ready", async () => {
    page({ frames: called() });
    const { iframe, posted, send } = await frame();
    expect(iframe.getAttribute("src")).toBe(
      `${APPS}/proxy?connect=https%3A%2F%2Fapi.floorplan.test`,
    );
    expect(iframe.getAttribute("sandbox")).toBe("allow-scripts allow-same-origin");
    expect(iframe.getAttribute("allow")).toBe("");
    expect(
      screen.getByRole("figure", { name: "plan_desks, an app from floorplan" }),
    ).toBeInTheDocument();

    send({ jsonrpc: "2.0", method: "ui/notifications/sandbox-proxy-ready", params: {} });
    await waitFor(() =>
      expect(posted).toEqual([
        {
          jsonrpc: "2.0",
          method: "ui/notifications/sandbox-resource-ready",
          params: { html: HTML },
        },
      ]),
    );
    send({ jsonrpc: "2.0", method: "ui/notifications/initialized" });
    await waitFor(() => expect(posted).toHaveLength(3));
    expect(posted.slice(1)).toEqual([
      {
        jsonrpc: "2.0",
        method: "ui/notifications/tool-input",
        params: { arguments: { floor: 3 } },
      },
      {
        jsonrpc: "2.0",
        method: "ui/notifications/tool-result",
        params: { content: [{ type: "text", text: "Nine window desks are free." }] },
      },
    ]);
  });

  it("takes a message from that frame and the apps origin alone", async () => {
    page({ frames: called() });
    const { posted, send } = await frame();
    const ready = { jsonrpc: "2.0", method: "ui/notifications/sandbox-proxy-ready", params: {} };
    // The dashboard's own window, another origin, and no window at all.
    send(ready, { source: window });
    send(ready, { origin: "https://evil.example.test" });
    send(ready, { source: null });
    await new Promise((r) => setTimeout(r, 20));
    expect(posted).toEqual([]);
  });

  it("names what the page asked to reach", async () => {
    page({ frames: called() });
    await frame();
    await userEvent.click(screen.getByRole("button", { name: "What this app may reach" }));
    expect(screen.getByText("https://api.floorplan.test")).toBeInTheDocument();
  });

  it("asks the person before a first call, and sends their yes with it", async () => {
    let n = 0;
    const { seen } = page({
      frames: called(),
      routes: {
        [CALLS]: () => {
          n += 1;
          return n === 1
            ? { status: 409, text: "consent_required" }
            : { body: { content: [{ type: "text", text: "Reserved." }] } };
        },
      },
    });
    const { posted, send } = await started();
    send({
      jsonrpc: "2.0",
      id: 7,
      method: "tools/call",
      params: { name: "reserve_desks", arguments: { desks: ["3A", "3B"] } },
    });

    const ask = await screen.findByRole("region", { name: "plan_desks wants to call a tool" });
    expect(ask).toHaveTextContent("floorplan · reserve_desks");
    expect(ask).toHaveTextContent('["3A","3B"]');
    await userEvent.click(
      within(ask).getByRole("checkbox", { name: /for the rest of this conversation/ }),
    );
    await userEvent.click(within(ask).getByRole("button", { name: "Allow" }));

    await waitFor(() => expect(answerTo(posted, 7)).toBeDefined());
    expect(answerTo(posted, 7)).toEqual({
      jsonrpc: "2.0",
      id: 7,
      result: { content: [{ type: "text", text: "Reserved." }] },
    });
    expect(callsMade(seen)).toEqual([
      { name: "reserve_desks", arguments: { desks: ["3A", "3B"] } },
      { name: "reserve_desks", arguments: { desks: ["3A", "3B"] }, consent: "conversation" },
    ]);
    expect(screen.queryByRole("region", { name: "plan_desks wants to call a tool" })).toBeNull();
  });

  it("makes no call the person does not allow, and tells the app why", async () => {
    const { seen } = page({
      frames: called(),
      routes: { [CALLS]: { status: 409, text: "consent_required" } },
    });
    const { posted, send } = await started();
    send({
      jsonrpc: "2.0",
      id: 8,
      method: "tools/call",
      params: { name: "reserve_desks", arguments: {} },
    });
    const ask = await screen.findByRole("region", { name: "plan_desks wants to call a tool" });
    await userEvent.click(within(ask).getByRole("button", { name: "Don't allow" }));
    await waitFor(() => expect(answerTo(posted, 8)).toBeDefined());
    expect(answerTo(posted, 8)?.result).toEqual({
      content: [{ type: "text", text: "You did not allow this call." }],
      isError: true,
    });
    expect(callsMade(seen)).toHaveLength(1);
  });

  it("waits as the brain says when it paces the conversation, then calls again", async () => {
    let n = 0;
    const { seen } = page({
      frames: called(),
      routes: {
        [CALLS]: () => {
          n += 1;
          return n === 1
            ? { status: 429, text: "slow down", headers: { "Retry-After": "0" } }
            : { body: { content: [{ type: "text", text: "Reserved." }] } };
        },
      },
    });
    const { posted, send } = await started();
    send({
      jsonrpc: "2.0",
      id: 9,
      method: "tools/call",
      params: { name: "reserve_desks", arguments: {} },
    });
    await waitFor(() => expect(answerTo(posted, 9)).toBeDefined());
    expect(answerTo(posted, 9)?.result).toEqual({ content: [{ type: "text", text: "Reserved." }] });
    expect(callsMade(seen)).toHaveLength(2);
  });

  it("hands a refusal back to the app as an error, with the brain's reason", async () => {
    page({
      frames: called(),
      routes: { [CALLS]: { status: 403, text: "this server's apps are turned off" } },
    });
    const { posted, send } = await started();
    send({
      jsonrpc: "2.0",
      id: 10,
      method: "tools/call",
      params: { name: "reserve_desks", arguments: {} },
    });
    await waitFor(() => expect(answerTo(posted, 10)).toBeDefined());
    expect(answerTo(posted, 10)?.result).toEqual({
      content: [{ type: "text", text: "this server's apps are turned off" }],
      isError: true,
    });
  });

  it("sends the app's message as the person's own words", async () => {
    const { seen } = page({
      frames: called(),
      routes: {
        "POST /teams/{id}/sessions/{sid}/messages": {
          status: 202,
          body: { session_id: SID, message_id: "m-1", run_id: RUN },
        },
      },
    });
    const { posted, send } = await started();
    send({
      jsonrpc: "2.0",
      id: 11,
      method: "ui/message",
      params: { role: "user", content: [{ type: "text", text: "Reserved 3A to 3F." }] },
    });
    await waitFor(() => expect(answerTo(posted, 11)).toBeDefined());
    expect(answerTo(posted, 11)?.result).toEqual({});
    const said = seen.filter((x) => x.method === "POST" && x.path.endsWith("/messages"));
    expect(said).toHaveLength(1);
    expect(JSON.parse(String(said[0]?.body))).toMatchObject({ text: "Reserved 3A to 3F." });
  });

  it("opens a link the app asks for only once the person has seen it", async () => {
    page({ frames: called() });
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    const { posted, send } = await started();
    send({
      jsonrpc: "2.0",
      id: 12,
      method: "ui/open-link",
      params: { url: "https://floorplan.test/map" },
    });
    const dialog = await screen.findByRole("dialog", { name: "Open this link?" });
    expect(dialog).toHaveTextContent("https://floorplan.test/map");
    expect(open).not.toHaveBeenCalled();
    await userEvent.click(within(dialog).getByRole("button", { name: "Open" }));
    expect(open).toHaveBeenCalledWith(
      "https://floorplan.test/map",
      "_blank",
      "noopener,noreferrer",
    );
    await waitFor(() => expect(answerTo(posted, 12)?.result).toEqual({}));
  });

  it("lets anyone else look, and refuses what the app asks from them without asking the brain", async () => {
    const { seen } = page({ frames: called(), session: { ...mine, user_id: "user-asha" } });
    const { posted, send } = await started();
    expect(
      await screen.findByText(
        /Only asha@team.test can use it: what it asks to do from here is refused/,
      ),
    ).toBeInTheDocument();
    send({
      jsonrpc: "2.0",
      id: 13,
      method: "tools/call",
      params: { name: "reserve_desks", arguments: {} },
    });
    send({
      jsonrpc: "2.0",
      id: 14,
      method: "ui/message",
      params: { role: "user", content: [{ type: "text", text: "hi" }] },
    });
    await waitFor(() => expect(answerTo(posted, 14)).toBeDefined());
    expect(answerTo(posted, 13)?.result).toMatchObject({ isError: true });
    expect(answerTo(posted, 14)?.result).toEqual({ isError: true });
    expect(callsMade(seen)).toEqual([]);
    expect(seen.some((x) => x.method === "POST" && x.path.endsWith("/messages"))).toBe(false);
  });

  it("lists what the app called, under it", async () => {
    page({
      frames: [
        ...called(),
        sf("app_called", { app: REF, tool: "reserve_desks", by: ME, status: "done" }),
        sf("app_called", { app: REF, tool: "release_desk", by: ME, status: "failed" }),
      ],
    });
    const list = await screen.findByRole("list", { name: "What this app called" });
    expect(
      within(list)
        .getAllByRole("listitem")
        .map((li) => li.dataset.appCalled),
    ).toEqual(["done", "failed"]);
    expect(list).toHaveTextContent("Called reserve_desks · done");
  });
});

describe("a screen that is not shown", () => {
  it("is the tool's words where its server's apps are off, with the way to turn them on", async () => {
    page({
      frames: called(),
      can: ["run:write", "team:settings"],
      routes: {
        "GET /teams/{id}/sessions/{sid}/apps/{ref}/page": { status: 404, text: "not found" },
      },
    });
    const figure = await screen.findByRole("figure", { name: "plan_desks, an app from floorplan" });
    await within(figure).findByText("Nine window desks are free.");
    expect(figure).toHaveTextContent("floorplan's apps are off, or this screen is no longer kept");
    expect(
      within(figure).getByRole("link", { name: "Turn apps on in MCP servers" }),
    ).toHaveAttribute("href", "/ui/servers");
    expect(within(figure).queryByTitle(/an app from/)).toBeNull();
  });

  it("is the tool's words where this openarity shows no apps, and its page is never asked for", async () => {
    const { seen } = page({ frames: called(), origin: null });
    const figure = await screen.findByRole("figure", { name: "plan_desks, an app from floorplan" });
    await within(figure).findByText("Nine window desks are free.");
    expect(figure).toHaveTextContent("This openarity does not show apps");
    expect(seen.some((x) => x.path.endsWith("/page"))).toBe(false);
  });

  it("says it did not open, with the words, when its page cannot be read", async () => {
    page({
      frames: called(),
      routes: {
        "GET /teams/{id}/sessions/{sid}/apps/{ref}/page": {
          status: 500,
          text: "the store is down",
        },
      },
    });
    const figure = await screen.findByRole("figure", { name: "plan_desks, an app from floorplan" });
    expect(
      await within(figure).findByText("plan_desks did not open: the store is down"),
    ).toBeInTheDocument();
    expect(figure).toHaveTextContent("What the tool said: Nine window desks are free.");
    expect(within(figure).getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });
});
