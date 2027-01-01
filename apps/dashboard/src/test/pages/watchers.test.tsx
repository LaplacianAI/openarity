import { QueryClient } from "@tanstack/react-query";
import { cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, onTestFinished, vi } from "vitest";

import { triggerKeys } from "@/api/scheduled";
import { setToken } from "@/api/token";
import type { Watcher } from "@/api/types";
import { brain, ME, pageOf, type Seen, STAMP, showAt, signedIn, TEAM } from "@/test/brain";

const toasts = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock("sonner", () => ({ toast: toasts, Toaster: () => null }));

const { Route: ListRoute } = await import("@/routes/ui.schedules.index");
const { Route: NewRoute } = await import("@/routes/ui.schedules.watchers.new");
const { Route: DetailRoute } = await import("@/routes/ui.schedules.watchers.$watcherId");
await Promise.all([pageOf(ListRoute), pageOf(NewRoute), pageOf(DetailRoute)]);

afterEach(() => {
  vi.unstubAllGlobals();
  toasts.success.mockClear();
  toasts.error.mockClear();
  window.sessionStorage.clear();
  setToken(null);
});

const ALL = ["schedule:read", "schedule:write"];
const SECRET = "oawh_EXAMPLEsecretNotReal0123456789abcdefghijklm";
const HOOK = "https://brain.example/hooks/watchers/abc";

function watcher(over: Partial<Watcher> = {}): Watcher {
  return {
    id: "w1",
    name: "prices",
    objective: "Tell me what moved.",
    source: "web_page",
    url: "https://example.com/prices",
    every_seconds: 7200,
    cooldown_seconds: 3600,
    agent_id: "a-scout",
    agent_name: "scout",
    target: { kind: "own" },
    session_id: "sess-1",
    status: "active",
    created_by: ME,
    created_at: STAMP,
    updated_at: STAMP,
    ...over,
  };
}

function at(path: string, client?: QueryClient) {
  return showAt(
    path,
    [
      ["/ui/schedules/", ListRoute],
      ["/ui/schedules/watchers/new", NewRoute],
      ["/ui/schedules/watchers/$watcherId", DetailRoute],
    ],
    false,
    client,
  );
}

/** Everything the client holds: every query's data and every mutation's. */
function held(client: QueryClient): string {
  return JSON.stringify([
    client
      .getQueryCache()
      .getAll()
      .map((q) => q.state.data),
    client
      .getMutationCache()
      .getAll()
      .map((m) => m.state.data),
  ]);
}

function bodyOf(seen: Seen[], method: string, path: string): unknown {
  const s = seen.find((x) => x.method === method && x.path.split("?")[0] === path);
  return s ? JSON.parse(String(s.body)) : undefined;
}

const DETAIL = {
  "GET /teams/{id}/watchers/{wid}/checks": {
    body: {
      items: [
        { checked_at: STAMP, outcome: "changed", detail: "price moved", run_id: "r1" },
        { checked_at: STAMP, outcome: "error", detail: "404 Not Found" },
      ],
    },
  },
};

/** The team's one agent, which a new watcher starts with. */
const AGENTS = {
  "GET /teams/{id}/agents": { body: { items: [{ id: "a-scout", name: "scout" }] } },
};

describe("making a watcher", () => {
  it("asks for what each source takes", async () => {
    brain({ ...signedIn(ALL), ...AGENTS });
    at("/ui/schedules/watchers/new");
    expect(await screen.findByLabelText("Page address")).toBeInTheDocument();
    expect(screen.getByLabelText("Only this part (optional)")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("radio", { name: "A feed" }));
    expect(screen.getByLabelText("Feed address")).toBeInTheDocument();
    expect(screen.queryByLabelText("Only this part (optional)")).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("radio", { name: "A webhook" }));
    expect(screen.queryByLabelText(/address/)).not.toBeInTheDocument();
    expect(screen.queryByLabelText("How often it looks")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Cooldown")).toBeInTheDocument();
  });

  it("sends a page with its selector and a cooldown of none", async () => {
    const seen = brain({
      ...signedIn(ALL),
      ...AGENTS,
      "POST /teams/{id}/watchers": { status: 201, body: watcher() },
      "GET /teams/{id}/watchers/{wid}": { body: watcher() },
      ...DETAIL,
    });
    const router = at("/ui/schedules/watchers/new");
    await userEvent.type(await screen.findByLabelText("Name"), "prices");
    await userEvent.type(screen.getByLabelText("What each run does"), "Tell me what moved.");
    await userEvent.type(screen.getByLabelText("Page address"), "https://example.com/prices");
    await userEvent.type(screen.getByLabelText("Only this part (optional)"), "#table");
    await userEvent.type(screen.getByLabelText("Cooldown"), "0");
    await screen.findByRole("button", { name: /^Agent scout$/ });
    await userEvent.click(screen.getByRole("button", { name: "Make watcher" }));

    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/schedules/watchers/w1"));
    expect(bodyOf(seen, "POST", `/teams/${TEAM}/watchers`)).toEqual({
      name: "prices",
      objective: "Tell me what moved.",
      source: "web_page",
      url: "https://example.com/prices",
      selector: "#table",
      cooldown_seconds: 0,
      agent_id: "a-scout",
    });
  });

  it("shows a webhook's address and secret once, keeps the secret out of the cache, and lets it go", async () => {
    brain({
      ...signedIn(ALL),
      ...AGENTS,
      "POST /teams/{id}/watchers": {
        status: 201,
        body: watcher({
          source: "webhook",
          url: undefined,
          hook_url: HOOK,
          secret: SECRET,
          status: "active",
        }),
      },
      "GET /teams/{id}/watchers/{wid}": {
        body: watcher({ source: "webhook", url: undefined, hook_url: HOOK }),
      },
      ...DETAIL,
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const router = at("/ui/schedules/watchers/new", client);
    await userEvent.type(await screen.findByLabelText("Name"), "deploys");
    await userEvent.type(screen.getByLabelText("What each run does"), "Summarise the deploy.");
    await userEvent.click(screen.getByRole("radio", { name: "A webhook" }));
    await screen.findByRole("button", { name: /^Agent scout$/ });
    await userEvent.click(screen.getByRole("button", { name: "Make watcher" }));

    const reveal = await screen.findByRole("region", { name: "The watcher's secret" });
    expect(within(reveal).getByText(SECRET)).toBeInTheDocument();
    expect(within(reveal).getByText(HOOK)).toBeInTheDocument();
    // The watcher it made is kept, without its secret.
    expect(client.getQueryData(["watchers", TEAM, "w1"])).toMatchObject({ hook_url: HOOK });
    expect(
      JSON.stringify(
        client
          .getQueryCache()
          .getAll()
          .map((q) => q.state.data),
      ),
    ).not.toContain(SECRET);
    expect(window.sessionStorage.getItem("openarity.session") ?? "").not.toContain(SECRET);
    expect(JSON.stringify(window.history.state ?? {})).not.toContain(SECRET);

    await userEvent.click(within(reveal).getByRole("button", { name: "I have copied it" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/schedules/watchers/w1"));
    await screen.findByRole("heading", { name: "prices" });
    expect(screen.queryByText(SECRET)).not.toBeInTheDocument();
    expect(document.body.innerHTML).not.toContain(SECRET);
    await waitFor(() => expect(held(client)).not.toContain(SECRET));
  });

  it("refuses an address that is not one, and sends nothing", async () => {
    const seen = brain({ ...signedIn(ALL), ...AGENTS });
    at("/ui/schedules/watchers/new");
    await userEvent.type(await screen.findByLabelText("Name"), "x");
    await userEvent.type(screen.getByLabelText("What each run does"), "y");
    await userEvent.type(screen.getByLabelText("Page address"), "example.com");
    await screen.findByRole("button", { name: /^Agent scout$/ });
    await userEvent.click(screen.getByRole("button", { name: "Make watcher" }));
    expect(await screen.findByText(/starting https:\/\//)).toBeInTheDocument();
    expect(seen.some((s) => s.method === "POST")).toBe(false);
  });

  it("needs an agent, as a schedule does", async () => {
    const seen = brain({
      ...signedIn(ALL),
      "GET /teams/{id}/agents": {
        body: {
          items: [
            { id: "a-scout", name: "scout" },
            { id: "a-ledger", name: "ledger" },
          ],
        },
      },
    });
    at("/ui/schedules/watchers/new");
    await userEvent.type(await screen.findByLabelText("Name"), "x");
    await userEvent.type(screen.getByLabelText("What each run does"), "y");
    await userEvent.click(screen.getByRole("radio", { name: "A webhook" }));
    await userEvent.click(screen.getByRole("button", { name: "Make watcher" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Choose the agent that runs it.");
    expect(screen.getByRole("button", { name: /^Agent / })).toHaveFocus();
    expect(seen.some((s) => s.method === "POST")).toBe(false);
  });
});

describe("a watcher's page", () => {
  it("says what it watches, and lists each look in words", async () => {
    brain({ ...signedIn(ALL), "GET /teams/{id}/watchers/{wid}": { body: watcher() }, ...DETAIL });
    at("/ui/schedules/watchers/w1");
    expect(
      await screen.findByText(/watches the page example.com\/prices, every 2 h/),
    ).toBeInTheDocument();
    expect(await screen.findByText("Changed: a run started")).toBeInTheDocument();
    expect(screen.getByText("Could not read it")).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Look now" })).toBeInTheDocument();
  });

  it("answers in a chat: opens it, and marks what it did as seen", async () => {
    const seen = brain({
      ...signedIn(ALL),
      "GET /teams/{id}/watchers/{wid}": {
        body: watcher({ target: { kind: "direct" }, earlier_session_id: "sess-own" }),
      },
      "GET /teams/{id}/watchers/{wid}/checks": {
        body: { items: [{ checked_at: STAMP, outcome: "error" }] },
      },
      "GET /teams/{id}/scheduled/news": {
        body: {
          items: [
            { name: "p", session_id: "x", watcher_id: "w1", outcome: "error", fired_at: STAMP },
          ],
          count: 1,
          more: false,
        },
      },
      "POST /teams/{id}/scheduled/news/seen": { status: 204 },
    });
    at("/ui/schedules/watchers/w1");
    expect(await screen.findByRole("link", { name: "Open the chat" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open them" })).toHaveAttribute(
      "href",
      "/ui/sessions/sess-own",
    );
    await waitFor(() =>
      expect(bodyOf(seen, "POST", `/teams/${TEAM}/scheduled/news/seen`)).toEqual({
        watcher_id: "w1",
      }),
    );
  });

  it("marks nothing seen when what it did could not be read", async () => {
    const seen = brain({
      ...signedIn(ALL),
      "GET /teams/{id}/watchers/{wid}": { body: watcher() },
      "GET /teams/{id}/watchers/{wid}/checks": { status: 500, body: { error: "down" } },
      "GET /teams/{id}/scheduled/news": {
        body: {
          items: [
            { name: "p", session_id: "x", watcher_id: "w1", outcome: "error", fired_at: STAMP },
          ],
          count: 1,
          more: false,
        },
      },
      "POST /teams/{id}/scheduled/news/seen": { status: 204 },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    at("/ui/schedules/watchers/w1", client);
    await waitFor(() => {
      expect(client.getQueryState(triggerKeys.history("watcher", TEAM, "w1"))?.status).toBe(
        "error",
      );
      expect(client.getQueryState(triggerKeys.news(TEAM))?.status).toBe("success");
      expect(client.isFetching()).toBe(0);
    });
    expect(seen.filter((s) => s.method === "POST")).toEqual([]);
  });

  it("asks for an agent before a secret or a look, where it has none", async () => {
    for (const [status, never] of [
      ["waiting_secret", "Generate secret"],
      ["active", "Look now"],
      ["paused", "Resume"],
    ] as const) {
      brain({
        ...signedIn(ALL),
        "GET /teams/{id}/watchers/{wid}": { body: watcher({ status, agent_id: undefined }) },
        ...DETAIL,
      });
      at("/ui/schedules/watchers/w1");
      expect(await screen.findByRole("button", { name: "Choose an agent" })).toBeInTheDocument();
      expect(screen.getByText("No agent")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: never })).not.toBeInTheDocument();
      cleanup();
    }
  });

  it("makes a webhook waiting for its secret one, shown here once and dropped on Done", async () => {
    const seen = brain({
      ...signedIn(ALL),
      "GET /teams/{id}/watchers/{wid}": {
        body: watcher({
          source: "webhook",
          url: undefined,
          hook_url: HOOK,
          status: "waiting_secret",
        }),
      },
      "POST /teams/{id}/watchers/{wid}/secret": {
        status: 201,
        body: { secret: SECRET, url: HOOK },
      },
      ...DETAIL,
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    at("/ui/schedules/watchers/w1", client);
    expect(await screen.findByText(/It starts once it has a secret/)).toBeInTheDocument();
    await userEvent.click(await screen.findByRole("button", { name: "Generate secret" }));
    const reveal = await screen.findByRole("region", { name: "The watcher's secret" });
    expect(within(reveal).getByText(SECRET)).toBeInTheDocument();
    expect(seen.filter((s) => s.path.endsWith("/secret"))).toHaveLength(1);

    await userEvent.click(within(reveal).getByRole("button", { name: "I have copied it" }));
    expect(screen.queryByText(SECRET)).not.toBeInTheDocument();
    await waitFor(() => expect(held(client)).not.toContain(SECRET));
  });

  it("offers a manager pause and delete on another's webhook, never its secret", async () => {
    brain({
      ...signedIn([...ALL, "schedule:manage", "run:write"]),
      "GET /teams/{id}/watchers/{wid}": {
        body: watcher({
          source: "webhook",
          url: undefined,
          hook_url: HOOK,
          created_by: "someone-else",
        }),
      },
      ...DETAIL,
    });
    at("/ui/schedules/watchers/w1");
    expect(await screen.findByText(/Made by someone else/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Pause" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "New secret" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit" })).not.toBeInTheDocument();

    cleanup();
    brain({
      ...signedIn([...ALL, "schedule:manage", "run:write"]),
      "GET /teams/{id}/watchers/{wid}": {
        body: watcher({
          source: "webhook",
          url: undefined,
          hook_url: HOOK,
          status: "waiting_secret",
          created_by: "someone-else",
        }),
      },
      ...DETAIL,
    });
    at("/ui/schedules/watchers/w1");
    expect(
      await screen.findByText("It starts once its maker generates its secret."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Generate secret" })).not.toBeInTheDocument();

    cleanup();
    brain({
      ...signedIn([...ALL, "schedule:manage", "run:write"]),
      "GET /teams/{id}/watchers/{wid}": { body: watcher({ created_by: "someone-else" }) },
      ...DETAIL,
    });
    at("/ui/schedules/watchers/w1");
    expect(await screen.findByRole("button", { name: "Pause" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Look now" })).not.toBeInTheDocument();
  });

  it("says when the browser will not copy the secret, and selects it to copy by hand", async () => {
    // The browser refuses, as it does on a plain http address.
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: () => Promise.reject(new Error("denied")) },
    });
    onTestFinished(() => {
      delete (navigator as { clipboard?: unknown }).clipboard;
    });
    brain({
      ...signedIn(ALL),
      "GET /teams/{id}/watchers/{wid}": {
        body: watcher({
          source: "webhook",
          url: undefined,
          hook_url: HOOK,
          status: "waiting_secret",
        }),
      },
      "POST /teams/{id}/watchers/{wid}/secret": {
        status: 201,
        body: { secret: SECRET, url: HOOK },
      },
      ...DETAIL,
    });
    at("/ui/schedules/watchers/w1");
    await userEvent.click(await screen.findByRole("button", { name: "Generate secret" }));
    const reveal = await screen.findByRole("region", { name: "The watcher's secret" });
    await userEvent.click(within(reveal).getByRole("button", { name: "Copy the secret" }));
    expect(await within(reveal).findByRole("alert")).toHaveTextContent(/copy it by hand/);
    expect(window.getSelection()?.toString()).toBe(SECRET);
  });

  it("lets a manager without schedule:write take over a webhook, shows its secret once, and lets it go", async () => {
    const gone = watcher({
      source: "webhook",
      url: undefined,
      hook_url: HOOK,
      status: "paused",
      paused_reason: "maker_gone",
      maker_cannot_resume: true,
      can_take_over: true,
      created_by: "someone-else",
    });
    brain({
      ...signedIn(["schedule:read", "schedule:manage", "run:write"]),
      "GET /teams/{id}/watchers/{wid}": { body: gone },
      "POST /teams/{id}/watchers/{wid}/take-over": {
        body: { ...gone, created_by: ME, secret: SECRET },
      },
      ...DETAIL,
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    at("/ui/schedules/watchers/w1", client);
    expect(await screen.findByText(/You may take it over/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Resume" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Take over" }));

    const reveal = await screen.findByRole("region", { name: "The watcher's secret" });
    expect(within(reveal).getByText(SECRET)).toBeInTheDocument();
    // It does not promise a resume this reader cannot make.
    expect(toasts.success).toHaveBeenCalledWith(
      expect.stringMatching(/resuming it needs schedule:write/),
    );
    expect(
      JSON.stringify(
        client
          .getQueryCache()
          .getAll()
          .map((q) => q.state.data),
      ),
    ).not.toContain(SECRET);
    await userEvent.click(within(reveal).getByRole("button", { name: "I have copied it" }));
    expect(screen.queryByText(SECRET)).not.toBeInTheDocument();
    await waitFor(() => expect(held(client)).not.toContain(SECRET));
  });

  it("says why its maker's actions are missing when who the reader is cannot be read", async () => {
    brain({
      ...signedIn(ALL),
      "GET /whoami": { status: 500, body: { error: "down" } },
      "GET /teams/{id}/watchers/{wid}": { body: watcher({ status: "proposed" }) },
      ...DETAIL,
    });
    at("/ui/schedules/watchers/w1");
    expect(await screen.findByText(/Who you are could not be read/)).toBeInTheDocument();
    expect(screen.getByText("Waiting for a yes: an agent proposed it.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Confirm" })).not.toBeInTheDocument();
    // What any writer may do stays.
    expect(screen.getByRole("button", { name: "Delete" })).toBeInTheDocument();

    // Waiting for its secret, it does not tell an unknown reader to make one.
    cleanup();
    brain({
      ...signedIn(ALL),
      "GET /whoami": { status: 500, body: { error: "down" } },
      "GET /teams/{id}/watchers/{wid}": {
        body: watcher({
          source: "webhook",
          url: undefined,
          hook_url: HOOK,
          status: "waiting_secret",
        }),
      },
      ...DETAIL,
    });
    at("/ui/schedules/watchers/w1");
    expect(await screen.findByText("It starts once it has a secret.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Generate secret" })).not.toBeInTheDocument();
  });

  it("promises a resume after Take over only to one who may make it", async () => {
    const gone = watcher({
      status: "paused",
      paused_reason: "maker_gone",
      maker_cannot_resume: true,
      can_take_over: true,
      created_by: "someone-else",
    });
    brain({
      ...signedIn([...ALL, "schedule:manage", "run:write"]),
      "GET /teams/{id}/watchers/{wid}": { body: gone },
      "POST /teams/{id}/watchers/{wid}/take-over": {
        body: { ...gone, created_by: ME, maker_cannot_resume: undefined, can_take_over: undefined },
      },
      ...DETAIL,
    });
    at("/ui/schedules/watchers/w1");
    await userEvent.click(await screen.findByRole("button", { name: "Take over" }));
    await waitFor(() =>
      expect(toasts.success).toHaveBeenCalledWith(
        "prices is yours; it stays paused until you resume it",
      ),
    );
    expect(screen.getByRole("button", { name: "Resume" })).toBeInTheDocument();
  });

  it("offers no Take over to a writer who does not manage schedules", async () => {
    brain({
      ...signedIn(ALL),
      "GET /teams/{id}/watchers/{wid}": {
        body: watcher({
          status: "paused",
          paused_reason: "maker_gone",
          maker_cannot_resume: true,
          can_take_over: true,
          created_by: "someone-else",
        }),
      },
      ...DETAIL,
    });
    at("/ui/schedules/watchers/w1");
    expect(await screen.findByRole("button", { name: "Delete" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Take over" })).not.toBeInTheDocument();
  });

  it("keeps no answer of a pause in the mutation cache once the page goes", async () => {
    brain({
      ...signedIn(ALL),
      "GET /teams/{id}/watchers/{wid}": { body: watcher() },
      "PATCH /teams/{id}/watchers/{wid}": { body: watcher({ status: "paused" }) },
      ...DETAIL,
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    at("/ui/schedules/watchers/w1", client);
    await userEvent.click(await screen.findByRole("button", { name: "Pause" }));
    await screen.findByRole("button", { name: "Resume" });
    cleanup();
    await waitFor(() => expect(client.getMutationCache().getAll()).toHaveLength(0));
  });

  it("sends a cooldown of none as 0, and clears a selector", async () => {
    const seen = brain({
      ...signedIn(ALL),
      "GET /teams/{id}/watchers/{wid}": { body: watcher({ selector: "#t" }) },
      "PATCH /teams/{id}/watchers/{wid}": { body: watcher() },
      ...DETAIL,
    });
    at("/ui/schedules/watchers/w1");
    await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
    const cooldown = screen.getByLabelText("Cooldown");
    await userEvent.clear(cooldown);
    await userEvent.type(cooldown, "0");
    await userEvent.clear(screen.getByLabelText("Only this part (optional)"));
    expect(screen.queryByLabelText("Page address")).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(bodyOf(seen, "PATCH", `/teams/${TEAM}/watchers/w1`)).toEqual({
        selector: "",
        cooldown_seconds: 0,
      }),
    );
  });
});

describe("the watchers list", () => {
  it("lists the reader's own, with what each watches", async () => {
    brain({
      ...signedIn(ALL),
      "GET /teams/{id}/scheduled/news": { body: { items: [], count: 0, more: false } },
      "GET /teams/{id}/watchers": {
        body: {
          items: [
            watcher(),
            watcher({
              id: "w2",
              name: "deploys",
              source: "webhook",
              url: undefined,
              status: "waiting_secret",
            }),
          ],
        },
      },
    });
    at("/ui/schedules?view=watchers");
    const list = await screen.findByRole("region", { name: "Your watchers" });
    expect(await within(list).findByText("its address is called")).toBeInTheDocument();
    expect(within(list).getByText("needs its secret")).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: "New watcher" })).toHaveAttribute(
      "href",
      "/ui/schedules/watchers/new",
    );
  });
});

describe("a watcher on a person's device", () => {
  const there = () =>
    watcher({
      source: "window",
      url: undefined,
      place: "Video editor",
      once: true,
      every_seconds: 90,
      cooldown_seconds: 300,
      target: { kind: "device", label: "Dana's laptop" },
    });

  it("says that it ends once it found that, and that it found nothing so far", async () => {
    brain({
      ...signedIn(ALL),
      "GET /teams/{id}/watchers/{wid}": { body: there() },
      "GET /teams/{id}/watchers/{wid}/checks": { body: { items: [] } },
    });
    at("/ui/schedules/watchers/w1");
    expect(await screen.findByText("Once it found that")).toBeInTheDocument();
    expect(await screen.findByText("It has found nothing yet.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Look now" })).not.toBeInTheDocument();
  });

  it("is renamed with its 90 seconds left as they are", async () => {
    const seen = brain({
      ...signedIn(ALL),
      "GET /teams/{id}/watchers/{wid}": { body: there() },
      "GET /teams/{id}/watchers/{wid}/checks": { body: { items: [] } },
      "PATCH /teams/{id}/watchers/{wid}": { body: { ...there(), name: "export" } },
    });
    at("/ui/schedules/watchers/w1");
    await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
    const name = await screen.findByLabelText("Name");
    await userEvent.clear(name);
    await userEvent.type(name, "export");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(bodyOf(seen, "PATCH", `/teams/${TEAM}/watchers/w1`)).toEqual({ name: "export" }),
    );
  });
});
