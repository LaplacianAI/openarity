/**
 * A tool's own screen (an MCP App) in a conversation: framed from the apps
 * origin through the brain's proxy, its messages taken from that frame alone,
 * how it is drawn, and who may use it.
 */
import { act, cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";

import { OPEN_WITHIN_MS } from "@/lib/app-limits";
import {
  APPS,
  answerTo,
  CALLS,
  call,
  called,
  callsMade,
  frame,
  HTML,
  loadSessionPage,
  ME,
  mine,
  page,
  press,
  REF,
  RUN,
  resetApps,
  SID,
  sf,
  started,
} from "@/test/app-page";
import { type Reply, type Seen, STAMP, TEAM } from "@/test/brain";

beforeAll(loadSessionPage);
afterEach(resetApps);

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
    await press(ask, "Allow");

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
    await press(ask, "Don't allow");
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
    await press(ask, "Send");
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
    await press(dialog, "Open");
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

describe("where an app is drawn", () => {
  const figure = () => screen.getByRole("figure", { name: "plan_desks from floorplan" });

  it("goes full screen from its button, tells the app, and comes back on Escape", async () => {
    page({ frames: called() });
    const { posted } = await started();
    await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
    expect(figure()).toHaveClass("fixed");
    // The page under it holds still.
    expect(document.body.style.overflow).toBe("hidden");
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
    expect(document.body.style.overflow).toBe("");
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
    await act(() => vi.advanceTimersByTimeAsync(OPEN_WITHIN_MS));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "plan_desks did not open: the apps' address did not answer.",
    );
    expect(figure()).not.toHaveClass("fixed");
    // The button that held focus went with full screen: focus is on Try again, not lost.
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Try again" }));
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
    await act(() => vi.advanceTimersByTimeAsync(OPEN_WITHIN_MS));
    await userEvent.click(await screen.findByRole("button", { name: "Try again" }));
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByRole("status", { name: "Opening plan_desks" })).toBeInTheDocument();
    await act(() => vi.advanceTimersByTimeAsync(OPEN_WITHIN_MS));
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

describe("who may use an app, when it cannot be told", () => {
  it("says so where the conversation's chat cannot be found", async () => {
    page({ frames: called(), session: { ...mine, channel_id: "gone" } });
    await started();
    expect(
      await screen.findByText(
        "Where this conversation is held could not be read, so what it asks to do from here is refused.",
      ),
    ).toBeInTheDocument();
  });
});

describe("what full screen holds, and what a failure leaves", () => {
  it("holds every scroller behind it still, and lets them go when the app goes", async () => {
    const main = document.createElement("main");
    main.style.overflow = "auto";
    document.body.append(main);
    try {
      page({ frames: called() });
      await started();
      await userEvent.click(screen.getByRole("button", { name: "Open full screen" }));
      expect(document.body.style.overflow).toBe("hidden");
      expect(main.style.overflow).toBe("hidden");
      // Gone while full screen: nothing is left held.
      cleanup();
      expect(document.body.style.overflow).toBe("");
      expect(main.style.overflow).toBe("auto");
    } finally {
      main.remove();
    }
  });

  it("takes no focus for a page that could not be read", async () => {
    page({
      frames: called(),
      routes: {
        "GET /teams/{id}/sessions/{sid}/apps/{ref}/page": {
          status: 500,
          text: "the store is down",
        },
      },
    });
    await screen.findByRole("button", { name: "Try again" });
    expect(document.activeElement).toBe(document.body);
  });

  it("takes no focus for a frame that did not open while focus was elsewhere", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    page({ frames: called() });
    await frame();
    await act(() => vi.advanceTimersByTimeAsync(OPEN_WITHIN_MS));
    await screen.findByRole("button", { name: "Try again" });
    expect(document.activeElement).toBe(document.body);
  });
});

describe("a link to a screen from a chat", () => {
  const OTHER = "7a2c9f5e-0000-4000-8000-0000000000aa";
  const teams = (items: { id: string; name: string }[], next?: string) => ({
    "GET /teams": { body: { items, ...(next ? { next_cursor: next } : {}) } },
  });
  const twoTeams = teams([
    { id: TEAM, name: "platform" },
    { id: OTHER, name: "facilities" },
  ]);
  /** Every read the page made for a team: its conversation, members, channels, anything. */
  const readsOf = (seen: Seen[], team: string) =>
    seen.filter((x) => x.path.startsWith(`/teams/${team}/`));
  const link = (team?: string) => `${team ? `team=${team}&` : ""}app=${encodeURIComponent(REF)}`;
  const scrolls = () => {
    const scrolled: Element[] = [];
    vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(function (this: Element) {
      scrolled.push(this);
    });
    return scrolled;
  };
  const shownApp = () => document.querySelector(`[data-app-ref="${REF}"]`);
  const failedRun = {
    id: RUN,
    session_id: SID,
    agent: "hub",
    status: "failed",
    input: "Desks for Thursday",
    output: null,
    error: "the model timed out",
    input_tokens: 1,
    output_tokens: 1,
    created_at: STAMP,
    started_at: STAMP,
    finished_at: STAMP,
    parent_run_id: null,
    depth: 0,
    hub: true,
    builder: false,
    delegates: [],
    reply: null,
  };

  it("opens the team it names, and only then reads anything", async () => {
    const { seen, router } = page({ frames: called(), routes: twoTeams, query: link(OTHER) });
    await screen.findByTitle("plan_desks, an app from floorplan");
    expect(readsOf(seen, OTHER).length).toBeGreaterThan(0);
    // Nothing at all was asked of the team that was open.
    expect(readsOf(seen, TEAM)).toEqual([]);
    expect(window.sessionStorage.getItem("openarity.team")).toBe(OTHER);
    // Chosen, the address lets go of it: picking another team later is not undone.
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("team"));
    expect(router.state.location.search).toMatchObject({ app: REF });
  });

  it("takes a team's id written in capitals as that team", async () => {
    const { seen } = page({ frames: called(), routes: twoTeams, query: link(OTHER.toUpperCase()) });
    await screen.findByTitle("plan_desks, an app from floorplan");
    expect(readsOf(seen, TEAM)).toEqual([]);
    expect(window.sessionStorage.getItem("openarity.team")).toBe(OTHER);
  });

  it("chooses nothing for a link to the team already open, and lets go of it", async () => {
    const { router } = page({ frames: called(), routes: twoTeams, query: link(TEAM) });
    await screen.findByTitle("plan_desks, an app from floorplan");
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("team"));
    expect(window.sessionStorage.getItem("openarity.team")).toBeNull();
  });

  it("says the conversation is in a team the reader is not in, reads nothing, and offers a way out", async () => {
    const { seen } = page({ frames: called(), query: link(OTHER) });
    expect(await screen.findByText("Not in your teams")).toBeInTheDocument();
    expect(screen.getByText(/a team you are not in/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Your sessions" })).toHaveAttribute(
      "href",
      "/ui/sessions",
    );
    expect(readsOf(seen, TEAM)).toEqual([]);
    expect(window.sessionStorage.getItem("openarity.team")).toBeNull();
  });

  it("says so too for a reader in no team", async () => {
    page({ frames: called(), routes: teams([]), query: link(OTHER) });
    expect(await screen.findByText("Not in your teams")).toBeInTheDocument();
  });

  it("says the teams could not be read, with Try again, rather than that there are none", async () => {
    const { seen } = page({
      frames: called(),
      routes: { "GET /teams": { status: 500, text: "the database is down" } },
      query: link(OTHER),
    });
    expect(await screen.findByRole("alert")).toHaveTextContent(/your teams/);
    expect(screen.queryByText("No team")).toBeNull();
    expect(screen.queryByText("Not in your teams")).toBeNull();
    expect(seen.filter((x) => x.path.includes("/sessions"))).toEqual([]);
  });

  it("holds the page while the teams are read, rather than say there are none", async () => {
    let answer: (r: Reply) => void = () => {};
    page({
      frames: called(),
      routes: { "GET /teams": () => new Promise<Reply>((r) => (answer = r)) },
      query: link(OTHER),
    });
    expect(await screen.findByRole("status", { name: "Opening its team" })).toBeInTheDocument();
    expect(screen.queryByText("No team")).toBeNull();
    answer(twoTeams["GET /teams"]);
    await screen.findByTitle("plan_desks, an app from floorplan");
  });

  describe("for a super admin, whose teams come a page at a time", () => {
    const firstPage = teams([{ id: TEAM, name: "platform" }], "next");

    it("opens a team past the first page, read on its own", async () => {
      const { seen } = page({
        frames: called(),
        routes: { ...firstPage, "GET /teams/{id}": { body: { id: OTHER, name: "facilities" } } },
        query: link(OTHER),
      });
      await screen.findByTitle("plan_desks, an app from floorplan");
      expect(seen.some((x) => x.path === `/teams/${OTHER}`)).toBe(true);
      expect(readsOf(seen, TEAM)).toEqual([]);
      expect(window.sessionStorage.getItem("openarity.team")).toBe(OTHER);
    });

    it("does not open a deleted team", async () => {
      page({
        frames: called(),
        routes: {
          ...firstPage,
          "GET /teams/{id}": {
            body: { id: OTHER, name: "facilities", deleted_at: STAMP, purge_at: STAMP },
          },
        },
        query: link(OTHER),
      });
      expect(await screen.findByText("Not in your teams")).toBeInTheDocument();
      expect(window.sessionStorage.getItem("openarity.team")).toBeNull();
    });

    it("says not theirs on a 404, and could not read on a 500", async () => {
      page({
        frames: called(),
        routes: { ...firstPage, "GET /teams/{id}": { status: 404, text: "no such team" } },
        query: link(OTHER),
      });
      expect(await screen.findByText("Not in your teams")).toBeInTheDocument();
      cleanup();
      resetApps();
      page({
        frames: called(),
        routes: { ...firstPage, "GET /teams/{id}": { status: 500, text: "the database is down" } },
        query: link(OTHER),
      });
      expect(await screen.findByRole("alert")).toHaveTextContent(/this team/);
      expect(screen.queryByText("Not in your teams")).toBeNull();
    });

    it("opens the team on Try again once it can be read", async () => {
      let reads = 0;
      const scrolled = scrolls();
      page({
        frames: called(),
        routes: {
          ...firstPage,
          "GET /teams/{id}": () => {
            reads++;
            return reads === 1
              ? { status: 500, text: "the database is down" }
              : { body: { id: OTHER, name: "facilities" } };
          },
        },
        query: link(OTHER),
      });
      const alert = await screen.findByRole("alert");
      await userEvent.click(within(alert).getByRole("button", { name: "Try again" }));
      await screen.findByTitle("plan_desks, an app from floorplan");
      await waitFor(() => expect(shownApp()).toHaveAttribute("data-found"));
      expect(scrolled).toEqual([shownApp()]);
      expect(window.sessionStorage.getItem("openarity.team")).toBe(OTHER);
    });
  });

  it("jumps to the screen it names, once, marks it, and says where it is", async () => {
    const scrolled = scrolls();
    const { push } = page({ frames: called(), query: link() });
    await screen.findByTitle("plan_desks, an app from floorplan");
    await waitFor(() => expect(shownApp()).toHaveAttribute("data-found"));
    expect(shownApp()).toHaveAttribute("aria-current", "location");
    // Focus starts there, on a short name rather than the whole screen.
    expect(shownApp()).toHaveFocus();
    expect(shownApp()).toHaveAccessibleName("Screen from plan_desks");
    // No ring round the whole screen: the mark and aria-current say where it is.
    expect(shownApp()).toHaveClass("outline-hidden", "scroll-mt-14");
    // The conversation goes on: the reader is not taken back to the screen.
    push(sf("message", { id: "m9", user_id: ME, parts: [{ type: "text", text: "Thanks" }] }));
    await screen.findByText("Thanks");
    expect(scrolled).toEqual([shownApp()]);
  });

  it("jumps once in the page's life, though the conversation is drawn again", async () => {
    const scrolled = scrolls();
    page({ frames: called(), query: link() });
    await screen.findByTitle("plan_desks, an app from floorplan");
    await waitFor(() => expect(scrolled).toHaveLength(1));
    // To the runs and back: the conversation is drawn anew.
    await userEvent.click(screen.getByRole("tab", { name: /Runs/ }));
    await userEvent.click(screen.getByRole("tab", { name: "Conversation" }));
    await screen.findByTitle("plan_desks, an app from floorplan");
    expect(scrolled).toHaveLength(1);
  });

  it("does nothing for a screen the conversation does not hold", async () => {
    const scrolled = scrolls();
    page({ frames: called(), query: "app=nope" });
    await screen.findByTitle("plan_desks, an app from floorplan");
    expect(scrolled).toEqual([]);
    expect(shownApp()).not.toHaveAttribute("data-found");
    expect(shownApp()).not.toHaveAttribute("aria-current");
  });

  it("opens on the conversation, not the runs, when it names a screen", async () => {
    // A failed latest run would open on the runs: a link to a screen wins.
    page({
      frames: called(),
      query: link(),
      routes: { "GET /teams/{id}/sessions/{sid}/runs": { body: { items: [failedRun] } } },
    });
    await waitFor(() => expect(screen.getByRole("tab", { name: /Runs/ })).toHaveTextContent("1"));
    expect(screen.getByRole("tab", { name: "Conversation" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("leaves a tab the address names as it is", async () => {
    const scrolled = scrolls();
    page({ frames: called(), query: `tab=runs&${link()}` });
    expect(await screen.findByRole("tab", { name: /Runs/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(scrolled).toEqual([]);
  });

  it("puts nothing that is not a team's id into a path, nor keeps it", async () => {
    const { seen } = page({
      frames: called(),
      routes: teams([{ id: TEAM, name: "platform" }], "next"),
      query: link("../whoami"),
    });
    expect(await screen.findByText("Not in your teams")).toBeInTheDocument();
    expect(seen.filter((x) => x.path.startsWith("/teams/") || x.path === "/whoami")).toEqual([]);
    expect(window.sessionStorage.getItem("openarity.team")).toBeNull();
  });

  it("opens a team past the first page only if the brain answers for that very team", async () => {
    page({
      frames: called(),
      routes: {
        ...teams([{ id: TEAM, name: "platform" }], "next"),
        "GET /teams/{id}": { body: { id: TEAM, name: "platform" } },
      },
      query: link(OTHER),
    });
    expect(await screen.findByText("Not in your teams")).toBeInTheDocument();
    expect(window.sessionStorage.getItem("openarity.team")).toBeNull();
  });

  it("chooses the linked team again for a link followed again, after another team was picked", async () => {
    const { router } = page({ frames: called(), routes: twoTeams, query: link(OTHER) });
    await screen.findByTitle("plan_desks, an app from floorplan");
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("team"));
    // The reader goes back to their first team, then follows the same link.
    // (As the switcher would: the team kept in the tab; the page reads it as it draws.)
    window.sessionStorage.setItem("openarity.team", TEAM);
    await act(() =>
      router.navigate({
        to: "/ui/sessions/$sessionId",
        params: { sessionId: SID },
        search: { team: OTHER, app: REF },
      } as never),
    );
    await waitFor(() => expect(window.sessionStorage.getItem("openarity.team")).toBe(OTHER));
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("team"));
  });

  it("reads the teams again on Try again, and opens the team then", async () => {
    let n = 0;
    page({
      frames: called(),
      routes: {
        "GET /teams": () => {
          n += 1;
          return n === 1 ? { status: 500, text: "the database is down" } : twoTeams["GET /teams"];
        },
      },
      query: link(OTHER),
    });
    const failed = await screen.findByRole("alert");
    await userEvent.click(within(failed).getByRole("button", { name: /try again/i }));
    await screen.findByTitle("plan_desks, an app from floorplan");
    expect(window.sessionStorage.getItem("openarity.team")).toBe(OTHER);
  });

  it("stops following the conversation's end once the screen is found, and says when more arrives", async () => {
    const { push } = page({ frames: called(), query: link() });
    await screen.findByTitle("plan_desks, an app from floorplan");
    await waitFor(() => expect(shownApp()).toHaveAttribute("data-found"));
    // Focus starts where the link pointed.
    expect(document.activeElement).toBe(shownApp());
    push(sf("message", { id: "m8", user_id: ME, parts: [{ type: "text", text: "And Friday?" }] }));
    await screen.findByText("And Friday?");
    expect(await screen.findByRole("button", { name: /New activity/ })).toBeInTheDocument();
  });

  it("takes an empty team or screen as none", async () => {
    const { seen } = page({ frames: called(), query: "team=&app=" });
    await screen.findByTitle("plan_desks, an app from floorplan");
    expect(readsOf(seen, TEAM).length).toBeGreaterThan(0);
  });
});
