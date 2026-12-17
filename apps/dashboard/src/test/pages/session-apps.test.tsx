/**
 * A tool's own screen (an MCP App) in a conversation: framed from the apps
 * origin through the brain's proxy, its messages taken from that frame alone,
 * and what it asks to do done by the dashboard, after asking the person.
 */
import { act, cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { setToken } from "@/api/token";
import { forgetHeights, OPEN_WITHIN, PACED_TRIES } from "@/components/app-view";
import {
  brain,
  feed,
  pageOf,
  type Reply,
  type Seen,
  STAMP,
  showAt,
  TEAM,
  team,
} from "@/test/brain";

const { Route } = await import("@/routes/ui.sessions.$sessionId");
await pageOf(Route);

afterEach(() => {
  vi.useRealTimers();
  forgetHeights();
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
  channels?: { id: string; name: string; provider: string }[];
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
    expect(screen.getByRole("figure", { name: "plan_desks from floorplan" })).toBeInTheDocument();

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
    expect(ask).toHaveTextContent(/\[\s*"3A",\s*"3B"\s*\]/);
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

  it("sends the app's message as the person's own words, once they have seen it", async () => {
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
    const ask = await screen.findByRole("region", {
      name: "plan_desks wants to send this as you",
    });
    expect(ask).toHaveTextContent("Reserved 3A to 3F.");
    expect(seen.some((x) => x.method === "POST" && x.path.endsWith("/messages"))).toBe(false);
    await userEvent.click(within(ask).getByRole("button", { name: "Send" }));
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
    const figure = await screen.findByRole("figure", { name: "plan_desks from floorplan" });
    await within(figure).findByText("Nine window desks are free.");
    expect(figure).toHaveTextContent("floorplan's apps are off, or this screen is no longer kept");
    expect(
      within(figure).getByRole("link", { name: "Turn apps on in MCP servers" }),
    ).toHaveAttribute("href", "/ui/servers");
    expect(within(figure).queryByTitle(/an app from/)).toBeNull();
  });

  it("is the tool's words where this openarity shows no apps, and its page is never asked for", async () => {
    const { seen } = page({ frames: called(), origin: null });
    const figure = await screen.findByRole("figure", { name: "plan_desks from floorplan" });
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
    const figure = await screen.findByRole("figure", { name: "plan_desks from floorplan" });
    expect(
      await within(figure).findByText("plan_desks did not open: the store is down"),
    ).toBeInTheDocument();
    expect(figure).toHaveTextContent("What the tool said: Nine window desks are free.");
    expect(within(figure).getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });
});

const call = (id: number, name = "reserve_desks", args: Record<string, unknown> = {}) => ({
  jsonrpc: "2.0",
  id,
  method: "tools/call",
  params: { name, arguments: args },
});
const CONSENT = { status: 409, text: "consent_required" };
const RESERVED = { body: { content: [{ type: "text", text: "Reserved." }] } };
const consentRegion = () =>
  screen.findByRole("region", { name: "plan_desks wants to call a tool" });

describe("what an app asks the person", () => {
  it("asks once a call: a yes the brain still wants again is an error, not a loop", async () => {
    const { seen } = page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { posted, send } = await started();
    send(call(20));
    await userEvent.click(within(await consentRegion()).getByRole("button", { name: "Allow" }));
    await waitFor(() => expect(answerTo(posted, 20)).toBeDefined());
    expect(answerTo(posted, 20)?.result).toEqual({
      content: [{ type: "text", text: "The call still needs your yes." }],
      isError: true,
    });
    expect(callsMade(seen)).toEqual([
      { name: "reserve_desks", arguments: {} },
      { name: "reserve_desks", arguments: {}, consent: "once" },
    ]);
    expect(screen.queryByRole("region", { name: "plan_desks wants to call a tool" })).toBeNull();
  });

  it("asks about two calls one at a time, and answers each", async () => {
    const { seen } = page({
      frames: called(),
      routes: { [CALLS]: (x) => (JSON.parse(String(x.body)).consent ? RESERVED : CONSENT) },
    });
    const { posted, send } = await started();
    send(call(21, "reserve_desks"));
    send(call(22, "release_desk"));
    const first = await consentRegion();
    expect(first).toHaveTextContent("reserve_desks");
    expect(screen.getAllByRole("region", { name: "plan_desks wants to call a tool" })).toHaveLength(
      1,
    );
    await userEvent.click(
      within(first).getByRole("checkbox", { name: /for the rest of this conversation/ }),
    );
    await userEvent.click(within(first).getByRole("button", { name: "Allow" }));
    const second = await waitFor(() => {
      const r = screen.getByRole("region", { name: "plan_desks wants to call a tool" });
      expect(r).toHaveTextContent("release_desk");
      return r;
    });
    // A new question starts unticked, whatever the last one was.
    expect(
      within(second).getByRole("checkbox", { name: /for the rest of this conversation/ }),
    ).not.toBeChecked();
    await userEvent.click(within(second).getByRole("button", { name: "Allow" }));
    await waitFor(() => expect(answerTo(posted, 22)).toBeDefined());
    expect(answerTo(posted, 21)?.result).toEqual(RESERVED.body);
    expect(answerTo(posted, 22)?.result).toEqual(RESERVED.body);
    expect(callsMade(seen)).toHaveLength(4);
  });

  it("does not ask again about a tool the person said no to, in that frame", async () => {
    const { seen } = page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { posted, send } = await started();
    send(call(23));
    await userEvent.click(
      within(await consentRegion()).getByRole("button", { name: "Don't allow" }),
    );
    await waitFor(() => expect(answerTo(posted, 23)).toBeDefined());
    send(call(24));
    await waitFor(() => expect(answerTo(posted, 24)).toBeDefined());
    expect(answerTo(posted, 24)?.result).toMatchObject({
      content: [{ type: "text", text: "You did not allow this call." }],
    });
    expect(screen.queryByRole("region", { name: "plan_desks wants to call a tool" })).toBeNull();
    expect(callsMade(seen).every((c) => c.consent === undefined)).toBe(true);
  });

  it("keeps no more than three questions waiting", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { posted, send } = await started();
    for (const [id, tool] of [
      [25, "a"],
      [26, "b"],
      [27, "c"],
      [28, "d"],
    ] as const) {
      send(call(id, tool));
    }
    await waitFor(() => expect(answerTo(posted, 28)).toBeDefined());
    expect(answerTo(posted, 28)?.result).toEqual({
      content: [{ type: "text", text: "Too many questions are waiting. Try again." }],
      isError: true,
    });
    expect(answerTo(posted, 25)).toBeUndefined();
  });

  it("shows every argument whole, with what would hide marked", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { send } = await started();
    const args = Object.fromEntries(
      Array.from({ length: 8 }, (_, i) => [`k${i}`, `v${i}`.padEnd(200, "x")]),
    );
    send(call(29, "reserve_desks", { ...args, file: "invoice\u202Etxt.exe" }));
    const ask = await consentRegion();
    const box = within(ask).getByLabelText("The call");
    expect(box).toHaveTextContent(`k7${"v7".padEnd(200, "x")}`);
    expect(box).toHaveTextContent("invoice\uFFFDtxt.exe");
  });

  it("gives up on a call the brain keeps pacing, after as many tries as it takes", async () => {
    const { seen } = page({
      frames: called(),
      routes: { [CALLS]: { status: 429, text: "slow down", headers: { "Retry-After": "0" } } },
    });
    const { posted, send } = await started();
    send(call(30));
    await waitFor(() => expect(answerTo(posted, 30)).toBeDefined());
    expect(answerTo(posted, 30)?.result).toEqual({
      content: [{ type: "text", text: "slow down" }],
      isError: true,
    });
    expect(callsMade(seen)).toHaveLength(PACED_TRIES + 1);
  });

  it("stops waiting on the brain when the app goes, and calls nothing more", async () => {
    const { seen } = page({
      frames: called(),
      routes: { [CALLS]: { status: 429, text: "slow down", headers: { "Retry-After": "1" } } },
    });
    const { send } = await started();
    send(call(31));
    await waitFor(() => expect(callsMade(seen)).toHaveLength(1));
    cleanup();
    await new Promise((r) => setTimeout(r, 1300));
    expect(callsMade(seen)).toHaveLength(1);
  });

  it("sends nothing the person does not want sent", async () => {
    const { seen } = page({ frames: called() });
    const { posted, send } = await started();
    send({
      jsonrpc: "2.0",
      id: 32,
      method: "ui/message",
      params: { role: "user", content: [{ type: "text", text: "Book all of floor 3." }] },
    });
    const ask = await screen.findByRole("region", { name: "plan_desks wants to send this as you" });
    await userEvent.click(within(ask).getByRole("button", { name: "Don't send" }));
    await waitFor(() => expect(answerTo(posted, 32)).toBeDefined());
    expect(answerTo(posted, 32)?.result).toEqual({ isError: true });
    expect(seen.some((x) => x.method === "POST" && x.path.endsWith("/messages"))).toBe(false);
  });

  it("opens only the last link asked for: the one before is not opened", async () => {
    page({ frames: called() });
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    const { posted, send } = await started();
    const link = (id: number, url: string) =>
      send({ jsonrpc: "2.0", id, method: "ui/open-link", params: { url } });
    link(33, "https://floorplan.test/one");
    await screen.findByRole("dialog", { name: "Open this link?" });
    link(34, "https://floorplan.test/two");
    await waitFor(() => expect(answerTo(posted, 33)?.result).toEqual({ isError: true }));
    const dialog = screen.getByRole("dialog", { name: "Open this link?" });
    expect(dialog).toHaveTextContent("https://floorplan.test/two");
    expect(dialog).toHaveTextContent("plan_desks, an app from floorplan, asked to open it");
    await userEvent.click(within(dialog).getByRole("button", { name: "Open" }));
    expect(open).toHaveBeenCalledTimes(1);
    expect(open).toHaveBeenCalledWith(
      "https://floorplan.test/two",
      "_blank",
      "noopener,noreferrer",
    );
  });
});

describe("where an app is drawn", () => {
  const figure = () => screen.getByRole("figure", { name: "plan_desks from floorplan" });

  it("goes full screen from its button, tells the app, and comes back on Escape", async () => {
    page({ frames: called() });
    const { posted } = await started();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    expect(figure()).toHaveClass("fixed");
    await waitFor(() =>
      expect(posted).toContainEqual(
        expect.objectContaining({
          method: "ui/notifications/host-context-changed",
          params: expect.objectContaining({
            displayMode: "fullscreen",
            availableDisplayModes: ["inline"],
          }),
        }),
      ),
    );
    await userEvent.keyboard("{Escape}");
    expect(figure()).not.toHaveClass("fixed");
  });

  it("stays inline when the app asks for full screen itself", async () => {
    page({ frames: called() });
    const { posted, send } = await started();
    send({
      jsonrpc: "2.0",
      id: 40,
      method: "ui/request-display-mode",
      params: { mode: "fullscreen" },
    });
    await waitFor(() => expect(answerTo(posted, 40)?.result).toEqual({ mode: "inline" }));
    expect(figure()).not.toHaveClass("fixed");
  });

  it("leaves full screen to ask the person, so the question is seen", async () => {
    page({ frames: called(), routes: { [CALLS]: CONSENT } });
    const { send } = await started();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    expect(figure()).toHaveClass("fixed");
    send(call(41));
    await consentRegion();
    await waitFor(() => expect(figure()).not.toHaveClass("fixed"));
  });

  it("keeps a height between the shortest and the tallest", async () => {
    page({ frames: called() });
    const { iframe, send } = await started();
    const size = (height: unknown) =>
      send({ jsonrpc: "2.0", method: "ui/notifications/size-changed", params: { height } });
    size(10);
    await waitFor(() => expect(iframe.parentElement).toHaveStyle({ height: "48px" }));
    size(400);
    await waitFor(() => expect(iframe.parentElement).toHaveStyle({ height: "400px" }));
    size(5000);
    await waitFor(() => expect(iframe.parentElement).toHaveStyle({ height: "720px" }));
    size(-1);
    size("x");
    await new Promise((r) => setTimeout(r, 20));
    expect(iframe.parentElement).toHaveStyle({ height: "720px" });
  });

  it("hands over the page and the call once, however often they are asked for", async () => {
    page({ frames: called() });
    const { posted, send } = await frame();
    const ready = { jsonrpc: "2.0", method: "ui/notifications/sandbox-proxy-ready", params: {} };
    const initialized = { jsonrpc: "2.0", method: "ui/notifications/initialized" };
    send(ready);
    send(initialized);
    send(ready);
    send(initialized);
    await waitFor(() => expect(posted).toHaveLength(3));
    await new Promise((r) => setTimeout(r, 20));
    expect(posted).toHaveLength(3);
  });

  it("says it did not open, out of full screen, and tells the old frame to go", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    page({ frames: called() });
    const { posted } = await frame();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    await act(() => vi.advanceTimersByTimeAsync(OPEN_WITHIN));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "plan_desks did not open: the apps' address did not answer.",
    );
    expect(figure()).not.toHaveClass("fixed");
    await new Promise((r) => setTimeout(r, 20));
    // Once: the frame that did not open is told, and nothing is said to it again.
    expect(
      posted.filter((m) => (m as { method?: string }).method === "ui/resource-teardown"),
    ).toEqual([{ jsonrpc: "2.0", id: "teardown-1", method: "ui/resource-teardown", params: {} }]);
  });

  it("waits again on another try, and says so again if that one does not open either", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    page({ frames: called() });
    await frame();
    await act(() => vi.advanceTimersByTimeAsync(OPEN_WITHIN));
    await userEvent.click(await screen.findByRole("button", { name: "Try again" }));
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByRole("status", { name: "Opening plan_desks" })).toBeInTheDocument();
    await act(() => vi.advanceTimersByTimeAsync(OPEN_WITHIN));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
  });

  it("tells the frame to go before it is taken away", async () => {
    page({ frames: called() });
    const { posted } = await started();
    cleanup();
    expect(posted).toContainEqual({
      jsonrpc: "2.0",
      id: "teardown-1",
      method: "ui/resource-teardown",
      params: {},
    });
  });
});

describe("who may use an app", () => {
  it("says why its own person cannot use it in a conversation held in another chat", async () => {
    const { seen } = page({
      frames: called(),
      session: { ...mine, channel_id: "slack" },
      channels: [{ id: "slack", name: "acme", provider: "slack" }],
    });
    const { posted, send } = await started();
    expect(
      await screen.findByText(
        "This conversation is held in Slack, so what it asks to do from here is refused.",
      ),
    ).toBeInTheDocument();
    send(call(50));
    send({ jsonrpc: "2.0", id: 51, method: "ui/open-link", params: { url: "https://x.test" } });
    await waitFor(() => expect(answerTo(posted, 51)).toBeDefined());
    expect(answerTo(posted, 50)?.result).toMatchObject({ isError: true });
    expect(answerTo(posted, 51)?.result).toEqual({ isError: true });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(callsMade(seen)).toEqual([]);
  });

  it("says what it takes when its own person may not act in the team", async () => {
    const { seen } = page({ frames: called(), can: [] });
    const { posted, send } = await started();
    expect(
      await screen.findByText("Using it takes run:write: what it asks to do from here is refused."),
    ).toBeInTheDocument();
    send(call(52));
    await waitFor(() => expect(answerTo(posted, 52)).toBeDefined());
    expect(callsMade(seen)).toEqual([]);
  });
});

describe("before an app can be drawn", () => {
  it("holds its place while the apps address loads, without saying there is none", async () => {
    let answer: (r: Reply) => void = () => {};
    page({
      frames: called(),
      routes: { "GET /auth/config": () => new Promise<Reply>((r) => (answer = r)) },
    });
    expect(await screen.findByRole("status", { name: "Opening plan_desks" })).toBeInTheDocument();
    expect(screen.queryByText(/does not show apps/)).toBeNull();
    answer({ body: { environment: "development", dev_token_accepted: true, apps_origin: APPS } });
    await frame();
  });

  it("is the tool's words where apps would be framed from the dashboard's own origin", async () => {
    const { seen } = page({ frames: called(), origin: window.location.origin });
    const figure = await screen.findByRole("figure", { name: "plan_desks from floorplan" });
    await within(figure).findByText("Nine window desks are free.");
    expect(figure).toHaveTextContent("apps address is the dashboard's own");
    expect(within(figure).queryByTitle(/an app from/)).toBeNull();
    expect(seen.some((x) => x.path.endsWith("/page"))).toBe(false);
  });
});
