import { QueryClient } from "@tanstack/react-query";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, onTestFinished, vi } from "vitest";

import { type Every, MAX_PAGES, teamChannelsKey } from "@/api/channels";
import { setToken } from "@/api/token";
import type { ListedChannel } from "@/api/types";
import { brain, feed, pageOf, STAMP, showAt, TEAM, team } from "@/test/brain";
import { axeProblems, failedLines, heldRoute, sent, stubScroll } from "@/test/helpers";

const { Route, tabsOf } = await import("@/routes/ui.channels.$channelId");
const { Route: ListRoute } = await import("@/routes/ui.channels.index");
const { Route: SessionRoute } = await import("@/routes/ui.sessions.$sessionId");
await pageOf(Route);
await pageOf(ListRoute);
await pageOf(SessionRoute);

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
});

const support = {
  id: "c1",
  team_id: TEAM,
  provider: "custom",
  name: "support",
  agent_id: "a1",
  last_message_at: STAMP,
  sessions_24h: 3,
  can_reply: false,
  takes_reply_url: false,
  bot_count: 0,
  bot_agents: [],
};
const HOOK_URL = "https://hooks.example.com/hooks/custom/c1";

/** A conversation on channel c1, as the sessions list gives it; each test names what differs. */
function chatOn(patch: object = {}) {
  return {
    id: "s9",
    channel_id: "c1",
    provider_ref: "U9",
    kind: "direct",
    status: "active",
    started_at: STAMP,
    last_message_at: STAMP,
    user_id: null,
    first_asked: "Chairs for the new floor",
    channel_name: "support",
    participant: null,
    last_message: "Chairs for the new floor",
    latest_run_status: null,
    ...patch,
  };
}

const at = (id: string, tab?: string) =>
  showAt(`/ui/channels/${id}${tab ? `?tab=${tab}` : ""}`, [
    ["/ui/channels/$channelId", Route],
    ["/ui/channels/", ListRoute],
  ]);

const listed = (...items: object[]) => ({
  "GET /teams/{id}/channels": { body: { items } },
});

/** Every route a Slack channel's page reads, with no bots: the tests name their own. */
const BOTS = { "GET /teams/{id}/channels/{channelID}/bots": { body: { items: [] } } };

describe("a channel's page", () => {
  it("says its platform, its bots and its last message, with Add a bot for a writer", async () => {
    const slack = { ...support, provider: "slack", name: "Acme Slack", bot_count: 2 };
    brain({ ...team(["channel:write", "session:read_all"]), ...listed(slack), ...BOTS });
    at("c1");
    expect(await screen.findByRole("heading", { name: "Acme Slack" })).toBeInTheDocument();
    expect(screen.getByText(/^Slack · 2 bots · last message/)).toBeInTheDocument();
    expect(screen.getByText("Receiving")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /add a bot/i })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /bots/i })).toHaveAttribute("aria-selected", "true");
  });

  // The brain counts only the conversations the reader may open: their quiet
  // is not the channel's, so a reader is told nothing of it.
  it("says how a channel is doing only to someone who reads every conversation", async () => {
    const slack = { ...support, provider: "slack", name: "Acme Slack" };
    brain({ ...team([]), ...listed(slack), ...BOTS });
    at("c1");
    await screen.findByRole("heading", { name: "Acme Slack" });
    expect(screen.queryByText("Receiving")).toBeNull();
  });

  it("says nothing of messages it may not count, nor bots the brain did not count", async () => {
    const slack = { ...support, provider: "slack", name: "Acme Slack", last_message_at: null };
    const { bot_count: _n, ...uncounted } = slack;
    brain({ ...team([]), ...listed(uncounted), ...BOTS });
    at("c1");
    await screen.findByRole("heading", { name: "Acme Slack" });
    expect(screen.getByText(/^Slack$/)).toBeInTheDocument();
    expect(screen.queryByText(/no messages yet/i)).toBeNull();
    expect(screen.queryByText(/0 bots/)).toBeNull();
  });

  it("says a channel has had no messages to someone who reads every conversation", async () => {
    const slack = { ...support, provider: "slack", name: "Acme Slack", last_message_at: null };
    brain({ ...team(["session:read_all"]), ...listed(slack), ...BOTS });
    at("c1");
    await screen.findByRole("heading", { name: "Acme Slack" });
    expect(screen.getByText(/· no messages yet/)).toBeInTheDocument();
  });

  it("gives the dashboard's channel no People: who writes there signed in", async () => {
    const dash = { ...support, provider: "dashboard", name: "Dashboard" };
    brain({ ...team([]), ...listed(dash) });
    at("c1", "people");
    await screen.findByRole("heading", { name: "Dashboard" });
    expect(screen.getAllByRole("tab").map((t) => t.textContent)).toEqual(["Settings", "Chats"]);
    expect(screen.getByRole("tab", { name: "Settings" })).toHaveAttribute("aria-selected", "true");
  });

  it("titles a long name, which it cuts to a line", async () => {
    const name = "A channel whose name is far longer than the header has room for";
    brain({ ...team([]), ...listed({ ...support, name }) });
    at("c1");
    expect(await screen.findByRole("heading", { name })).toHaveAttribute("title", name);
  });

  it("offers no bots, and no Add a bot, on a custom webhook", async () => {
    brain({ ...team(["channel:write"]), ...listed(support) });
    at("c1");
    await screen.findByRole("heading", { name: "support" });
    expect(screen.queryByRole("tab", { name: /bots/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /add a bot/i })).toBeNull();
    expect(screen.getByRole("tab", { name: /settings/i })).toHaveAttribute("aria-selected", "true");
  });

  it("keeps the tab in the address, and ignores one it does not have", async () => {
    brain({ ...team([]), ...listed(support), "GET /teams/{id}/sessions": { body: { items: [] } } });
    const router = at("c1", "bots");
    await screen.findByRole("heading", { name: "support" });
    expect(screen.getByRole("tab", { name: /settings/i })).toHaveAttribute("aria-selected", "true");
    await userEvent.click(screen.getByRole("tab", { name: /chats/i }));
    await waitFor(() => expect(router.state.location.search).toEqual({ tab: "chats" }));
  });

  it("says when the channel is not in the team, and leads back to the list", async () => {
    brain({ ...team([]), ...listed(support) });
    at("gone");
    expect(await screen.findByText("This channel isn't in the team")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "All channels" })).toHaveAttribute(
      "href",
      "/ui/channels",
    );
  });

  it("finds its channel past the first page of the list", async () => {
    brain({
      ...team([]),
      "GET /teams/{id}/channels": (s) =>
        s.path.includes("cursor=more")
          ? { body: { items: [{ ...support, id: "c9", name: "later" }] } }
          : { body: { items: [support], next_cursor: "more" } },
    });
    at("c9");
    expect(await screen.findByRole("heading", { name: "later" })).toBeInTheDocument();
  });

  it("shows the brain's error reading the channel, with a way to try again", async () => {
    brain({
      ...team([]),
      "GET /teams/{id}/channels": { status: 500, text: "the database is down" },
    });
    at("c1");
    expect(await screen.findByText(/the database is down/)).toBeInTheDocument();
  });

  it("says what changing it takes, to a reader", async () => {
    brain({ ...team([]), ...listed(support) });
    at("c1");
    expect(await screen.findByText("channel:write")).toBeInTheDocument();
  });
});

describe("settings", () => {
  it("gives a custom webhook's URL, and its secret only as where it is kept", async () => {
    brain({ ...team([]), ...listed({ ...support, hook_url: HOOK_URL }) });
    at("c1");
    expect(await screen.findByText("Webhook URL")).toBeInTheDocument();
    expect(screen.getByText(`POST ${HOOK_URL}`)).toBeInTheDocument();
    expect(screen.getByText(/in the secret store/i)).toBeInTheDocument();
  });

  it("gives the path when the brain has no public address", async () => {
    brain({ ...team([]), ...listed(support) });
    at("c1");
    expect(await screen.findByText("Webhook path")).toBeInTheDocument();
    expect(screen.getByText("POST /hooks/custom/c1")).toBeInTheDocument();
  });

  // A bot's addresses are its own, on its bot; the channel claims none.
  it("gives no webhook for a channel with bots", async () => {
    brain({ ...team([]), ...listed({ ...support, provider: "slack" }), ...BOTS });
    at("c1", "settings");
    await screen.findByRole("heading", { name: "support" });
    expect(screen.queryByText(/Webhook (URL|path)/)).toBeNull();
  });

  // The team's app has no webhook, no secret and no senders to tell anything:
  // what goes with it is the computers people linked.
  it("gives the app's channel no webhook, and says whose computers go with it", async () => {
    brain({
      ...team(["channel:write"]),
      ...listed({ ...support, provider: "device", name: "Openarity app", bot_count: 1 }),
      ...BOTS,
    });
    at("c1", "settings");
    expect(
      await screen.findByText(
        "Signs out every computer linked to it, for good. Its chats stay readable.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Webhook|secret|token|platform/i)).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Disconnect" }));
    expect(await screen.findByRole("dialog")).toHaveTextContent(/everyone links theirs again/);
  });

  // Every team has the dashboard's channel, made with the team: there is
  // nothing to disconnect, and no webhook reaches it.
  it("shows the dashboard's channel as built in, with no disconnect and no webhook", async () => {
    brain({
      ...team(["channel:write"]),
      ...listed({ ...support, id: "dash", name: "Dashboard", provider: "dashboard" }),
    });
    at("dash");
    expect(
      await screen.findByText(
        "Built in: every team has this channel, so it cannot be disconnected.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /disconnect/i })).toBeNull();
    expect(screen.queryByText(/Webhook/)).toBeNull();
  });

  it("offers no disconnect without channel:write, and says what it takes", async () => {
    brain({ ...team([]), ...listed(support) });
    at("c1");
    expect(await screen.findByText(/disconnecting needs channel:write/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^disconnect$/i })).toBeNull();
  });

  it("disconnects once it is confirmed, shows the brain's refusal, then goes back to the list", async () => {
    let refused = true;
    const seen = brain({
      ...team(["channel:write"]),
      ...listed(support),
      "DELETE /teams/{id}/channels/{channelID}": () =>
        refused ? { status: 500, text: "the secret store is sealed" } : { status: 204 },
    });
    const router = at("c1");

    await userEvent.click(await screen.findByRole("button", { name: /^disconnect$/i }));
    expect(seen.some((s) => s.method === "DELETE")).toBe(false);
    const confirm = await screen.findByRole("dialog", { name: "Disconnect support?" });
    await userEvent.click(within(confirm).getByRole("button", { name: /^disconnect$/i }));
    expect(await within(confirm).findByRole("alert")).toHaveTextContent(
      "the secret store is sealed",
    );

    refused = false;
    await userEvent.click(within(confirm).getByRole("button", { name: /^disconnect$/i }));
    await waitFor(() => expect(router.state.location.pathname).toMatch(/^\/ui\/channels\/?$/));
    expect(seen.filter((s) => s.method === "DELETE").map((s) => s.path)).toEqual([
      `/teams/${TEAM}/channels/c1`,
      `/teams/${TEAM}/channels/c1`,
    ]);
  });

  it("says Telegram replies go into the chat, and offers no reply URL even to a writer", async () => {
    brain({
      ...team(["channel:write"]),
      ...listed({ ...support, provider: "telegram", can_reply: true }),
      ...BOTS,
    });
    at("c1", "settings");
    expect(await screen.findByText(/back into the telegram chat/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /where replies go/i })).toBeNull();
  });
});

describe("where a custom channel's replies go", () => {
  const replying = { ...support, can_reply: true, takes_reply_url: true };
  const URL_ = "https://support.example.com/replies";

  it("says where they go, or that they are not sent", async () => {
    brain({ ...team([]), ...listed({ ...replying, reply_url: URL_ }) });
    at("c1");
    expect(await screen.findByText(URL_)).toBeInTheDocument();
  });

  it("says a channel with no reply URL sends no replies, and offers no edit to a reader", async () => {
    brain({ ...team([]), ...listed(replying) });
    at("c1");
    expect(
      await screen.findByText(/not set, so the team's replies are not sent/i),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /where replies go/i })).toBeNull();
  });

  // A provider that cannot reply has nothing to set.
  it("is not offered where the provider cannot reply", async () => {
    brain({ ...team(["channel:write"]), ...listed(support) });
    at("c1");
    await screen.findByRole("heading", { name: "support" });
    expect(screen.queryByText("Replies to")).toBeNull();
  });

  // The spaces are dropped by the url input itself; as a text input it would
  // send them, and the brain would refuse the URL.
  it("saves a reply URL, without the spaces around it, and shows it", async () => {
    let saved = false;
    const seen = brain({
      ...team(["channel:write"]),
      "GET /teams/{id}/channels": () => ({
        body: { items: [saved ? { ...replying, reply_url: URL_ } : replying] },
      }),
      "PATCH /teams/{id}/channels/{cid}": () => {
        saved = true;
        return { body: { ...replying, reply_url: URL_ } };
      },
    });
    at("c1");
    await userEvent.click(await screen.findByRole("button", { name: "Set where replies go" }));
    const dialog = await screen.findByRole("dialog", { name: "Replies from support" });
    await userEvent.type(within(dialog).getByLabelText("Reply URL"), `  ${URL_} `);
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent(seen, "PATCH")).toEqual({ reply_url: URL_ }));
    expect(await screen.findByText(URL_)).toBeInTheDocument();
  });

  it("stops replies with null", async () => {
    const seen = brain({
      ...team(["channel:write"]),
      ...listed({ ...replying, reply_url: URL_ }),
      "PATCH /teams/{id}/channels/{cid}": { body: replying },
    });
    at("c1");
    await userEvent.click(await screen.findByRole("button", { name: "Change where replies go" }));
    const dialog = await screen.findByRole("dialog", { name: "Replies from support" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Stop replies" }));
    await waitFor(() => expect(sent(seen, "PATCH")).toEqual({ reply_url: null }));
  });

  it("shows why the brain refused a URL, and keeps the dialog open", async () => {
    brain({
      ...team(["channel:write"]),
      ...listed(replying),
      "PATCH /teams/{id}/channels/{cid}": {
        status: 400,
        text: "reply_url must not have a query or a fragment",
      },
    });
    at("c1");
    await userEvent.click(await screen.findByRole("button", { name: "Set where replies go" }));
    const dialog = await screen.findByRole("dialog", { name: "Replies from support" });
    await userEvent.type(within(dialog).getByLabelText("Reply URL"), `${URL_}?token=1`);
    await userEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("must not have a query");
  });
});

describe("telling senders nobody has let in", () => {
  const bot = { ...support, provider: "telegram", can_notify: true, notify_strangers: true };

  it("says whether they are told, and offers no switch to a reader", async () => {
    brain({ ...team([]), ...listed(bot), ...BOTS });
    at("c1", "settings");
    expect(await screen.findByText(/told once that they are waiting/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /stop telling them/i })).toBeNull();
  });

  it("is not offered where the provider sends no notices", async () => {
    brain({ ...team(["channel:write"]), ...listed(support) });
    at("c1");
    await screen.findByRole("heading", { name: "support" });
    expect(screen.queryByText("Waiting senders")).toBeNull();
  });

  // Only the switch is sent: the rest is left as it is.
  it("switches it off, sending only that, and says so", async () => {
    let off = false;
    const seen = brain({
      ...team(["channel:write"]),
      "GET /teams/{id}/channels": () => ({
        body: { items: [off ? { ...bot, notify_strangers: false } : bot] },
      }),
      "PATCH /teams/{id}/channels/{cid}": () => {
        off = true;
        return { body: { ...bot, notify_strangers: false } };
      },
      ...BOTS,
    });
    at("c1", "settings");
    await userEvent.click(await screen.findByRole("button", { name: /stop telling them/i }));
    expect(await screen.findByText(/not told anything/i)).toBeInTheDocument();
    expect(sent(seen, "PATCH")).toEqual({ notify_strangers: false });
  });

  it("shows the brain's refusal", async () => {
    brain({
      ...team(["channel:write"]),
      ...listed(bot),
      ...BOTS,
      "PATCH /teams/{id}/channels/{cid}": { status: 400, body: "this provider sends no notices" },
    });
    at("c1", "settings");
    await userEvent.click(await screen.findByRole("button", { name: /stop telling them/i }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/sends no notices/);
  });
});

describe("the fast model of the team's app", () => {
  const app = { ...support, provider: "device", name: "Our app", takes_fast_model: true };
  const agents = {
    "GET /teams/{id}/agents": {
      body: {
        items: [
          { id: "a1", name: "helper", model: { name: "big-one", max_tokens: 9 } },
          { id: "a2", name: "other", model: { name: "big-one", max_tokens: 9 } },
          { id: "a3", name: "small", model: { name: "quick-one", max_tokens: 9 } },
        ],
      },
    },
  };

  it("starts as none, suggests what the agents use, and saves what is typed", async () => {
    let has: string | null = null;
    const seen = brain({
      ...team(["channel:write"]),
      ...BOTS,
      ...agents,
      "GET /teams/{id}/channels": () => ({ body: { items: [{ ...app, fast_model: has }] } }),
      "PATCH /teams/{id}/channels/{cid}": () => {
        has = "quick-one";
        return { body: { ...app, fast_model: has } };
      },
    });
    at("c1", "settings");
    expect(await screen.findByText(/your agents do every step/i)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Choose a fast model" }));
    const box = await screen.findByRole("dialog", { name: "Fast model" });
    expect(within(box).getByRole("button", { name: "Save" })).toBeDisabled();
    expect(within(box).queryByRole("button", { name: "Use none" })).toBeNull();
    await waitFor(() =>
      expect([...box.querySelectorAll("option")].map((o) => o.value)).toEqual([
        "big-one",
        "quick-one",
      ]),
    );
    expect(await axeProblems(box)).toEqual([]);
    await userEvent.type(within(box).getByLabelText("Model"), " quick-one ");
    await userEvent.click(within(box).getByRole("button", { name: "Save" }));
    expect(await screen.findByText("quick-one")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(sent(seen, "PATCH")).toEqual({ fast_model: "quick-one" });
  });

  it("says why a name was not saved, and keeps what was typed", async () => {
    brain({
      ...team(["channel:write"]),
      ...BOTS,
      ...agents,
      ...listed({ ...app, fast_model: "quick-one" }),
      "PATCH /teams/{id}/channels/{cid}": {
        status: 400,
        body: '"quik" was not saved: the model endpoint answered 404 Not Found',
      },
    });
    at("c1", "settings");
    await userEvent.click(await screen.findByRole("button", { name: "Change the fast model" }));
    const model = await screen.findByLabelText("Model");
    await userEvent.clear(model);
    await userEvent.type(model, "quik");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/answered 404/);
    expect(model).toHaveValue("quik");
  });

  it("does one thing at a time while a model is asked", async () => {
    let answers = () => {};
    const asked = new Promise<void>((done) => {
      answers = done;
    });
    const seen = brain({
      ...team(["channel:write"]),
      ...BOTS,
      ...agents,
      ...listed({ ...app, fast_model: "quick-one" }),
      "PATCH /teams/{id}/channels/{cid}": async () => {
        await asked;
        return { body: { ...app, fast_model: "big-one" } };
      },
    });
    at("c1", "settings");
    await userEvent.click(await screen.findByRole("button", { name: "Change the fast model" }));
    const model = await screen.findByLabelText("Model");
    await userEvent.clear(model);
    await userEvent.type(model, "big-one{Enter}");
    await waitFor(() => expect(screen.getByRole("button", { name: "Use none" })).toBeDisabled());
    expect(screen.getByRole("button", { name: "Cancel" })).toBeDisabled();
    await userEvent.type(model, "{Enter}{Escape}");
    expect(screen.getByRole("dialog", { name: "Fast model" })).toBeInTheDocument();
    answers();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(seen.filter((r) => r.method === "PATCH")).toHaveLength(1);
  });

  it("is taken away with Use none", async () => {
    let done = () => {};
    const saved = new Promise<void>((is) => {
      done = is;
    });
    const seen = brain({
      ...team(["channel:write"]),
      ...BOTS,
      ...agents,
      ...listed({ ...app, fast_model: "quick-one" }),
      "PATCH /teams/{id}/channels/{cid}": async () => {
        await saved;
        return { body: { ...app, fast_model: null } };
      },
    });
    at("c1", "settings");
    await userEvent.click(await screen.findByRole("button", { name: "Change the fast model" }));
    await userEvent.type(await screen.findByLabelText("Model"), "-2");
    await userEvent.click(screen.getByRole("button", { name: "Use none" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Save" })).toBeDisabled());
    done();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(sent(seen, "PATCH")).toEqual({ fast_model: null });
  });

  it("is read by who may not change it, and is not there for other channels", async () => {
    brain({ ...team([]), ...BOTS, ...listed({ ...app, fast_model: "quick-one" }) });
    at("c1", "settings");
    expect(await screen.findByText("quick-one")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /fast model/i })).toBeNull();
  });
});

describe("what a conversation is sent while a run works", () => {
  const bot = { ...support, provider: "telegram", can_show_events: true, reply_mode: "final" };

  it("says the answer goes alone, and switches to each step, sending only that", async () => {
    let events = false;
    const seen = brain({
      ...team(["channel:write"]),
      "GET /teams/{id}/channels": () => ({
        body: { items: [events ? { ...bot, reply_mode: "events" } : bot] },
      }),
      "PATCH /teams/{id}/channels/{cid}": () => {
        events = true;
        return { body: { ...bot, reply_mode: "events" } };
      },
      ...BOTS,
    });
    at("c1", "settings");
    expect(await screen.findByText(/nothing until the answer/i)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: /send each step/i }));
    expect(await screen.findByText(/every message stays in the chat/i)).toBeInTheDocument();
    expect(sent(seen, "PATCH")).toEqual({ reply_mode: "events" });
  });

  it("is not offered where the provider sends no steps", async () => {
    brain({ ...team(["channel:write"]), ...listed(support) });
    at("c1");
    await screen.findByRole("heading", { name: "support" });
    expect(screen.queryByText("While it works")).toBeNull();
  });

  it("shows the brain's refusal", async () => {
    brain({
      ...team(["channel:write"]),
      ...listed(bot),
      ...BOTS,
      "PATCH /teams/{id}/channels/{cid}": { status: 400, body: "this provider sends no steps" },
    });
    at("c1", "settings");
    await userEvent.click(await screen.findByRole("button", { name: /send each step/i }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/sends no steps/);
  });
});

describe("a WhatsApp channel's number", () => {
  const wa = {
    ...support,
    id: "w1",
    name: "whatsapp-support",
    provider: "whatsapp",
    can_pair: true,
  };
  const QR_TEXT = "2@not-to-be-shown,abc=,def=,1";

  /** A pairing route that answers each GET with the next state, the last repeating. */
  function states(...ps: object[]) {
    let n = 0;
    return () => ({ body: ps[Math.min(n++, ps.length - 1)] });
  }

  it("draws the QR it was given, never its text, and says when the number is linked", async () => {
    const seen = brain({
      ...team(["channel:write"]),
      ...listed(wa),
      ...BOTS,
      "POST /teams/{id}/channels/{channelID}/pairing": {
        status: 202,
        body: { state: "pairing", method: "qr", held: true },
      },
      "GET /teams/{id}/channels/{channelID}/pairing": states(
        { state: "unpaired", held: true },
        { state: "pairing", method: "qr", qr: QR_TEXT, held: true },
        { state: "connected", phone: "919876543210", held: true },
      ),
    });
    at("w1", "settings");
    await userEvent.click(await screen.findByRole("button", { name: "Show a QR code" }));
    const pairs = seen.filter((s) => s.method === "POST" && s.path.endsWith("/pairing"));
    expect(pairs.map((s) => JSON.parse(String(s.body)))).toEqual([{ method: "qr" }]);
    expect(await screen.findByRole("img", { name: /QR code to scan/ })).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(QR_TEXT);
    expect(await screen.findByText("+919876543210")).toBeInTheDocument();
  });

  // The QR is what lets a phone link the channel: someone who cannot change
  // channels is never shown it, and it is never even asked for.
  it("never reads the pairing for someone without channel:write", async () => {
    const seen = brain({
      ...team([]),
      ...listed(wa),
      ...BOTS,
      "GET /teams/{id}/channels/{channelID}/pairing": {
        body: { state: "pairing", qr: QR_TEXT, held: true },
      },
    });
    at("w1", "settings");
    expect(
      await screen.findByText(/linked by pairing a phone, which needs channel:write/i),
    ).toBeInTheDocument();
    expect(seen.some((s) => s.path.endsWith("/pairing"))).toBe(false);
  });

  // A number another team's channel also links answers only once each has a word.
  it("asks for this channel's word when its number is shared, then sets it", async () => {
    let answered = false;
    const seen = brain({
      ...team(["channel:write"]),
      ...listed({ ...wa, trigger_word: null }),
      ...BOTS,
      "GET /teams/{id}/channels/{channelID}/pairing": () => ({
        body: {
          state: "connected",
          phone: "918939512050",
          held: true,
          needs_trigger_word: !answered,
          shared_with: [
            {
              channel_id: "o1",
              team_id: "other",
              name: "shrijeeth-personal",
              trigger_word: "@Fduv",
              editable: true,
            },
          ],
        },
      }),
      "PATCH /teams/{id}/channels/{cid}": () => {
        answered = true;
        return { body: { ...wa, trigger_word: "@Dhars" } };
      },
    });
    at("w1", "settings");
    const form = await screen.findByRole("form", { name: /trigger words for a shared number/i });
    await userEvent.type(within(form).getByLabelText(/this channel's trigger word/i), "@Dhars");
    await userEvent.click(within(form).getByRole("button", { name: /start answering/i }));
    await waitFor(() => expect(sent(seen, "PATCH")).toEqual({ trigger_word: "@Dhars" }));
  });
});

describe("a custom channel's agent", () => {
  const agents = {
    "GET /teams/{id}/agents": {
      body: {
        items: [
          { id: "a1", name: "triage" },
          { id: "a2", name: "billing" },
        ],
      },
    },
    "GET /teams/{id}/agents/{agentID}": { body: { id: "a1", name: "triage" } },
  };

  it("is shown, and another given in place once confirmed", async () => {
    const seen = brain({
      ...team(["channel:write"]),
      ...agents,
      ...listed(support),
      "PATCH /teams/{id}/channels/{channelID}": { body: { ...support, agent_id: "a2" } },
    });
    at("c1");
    expect(await screen.findByText("triage")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Give it another agent" }));
    await userEvent.click(await screen.findByRole("button", { name: /^another agent/i }));
    await userEvent.click(await screen.findByRole("option", { name: "billing" }));
    expect(seen.some((s) => s.method === "PATCH")).toBe(false);
    await userEvent.click(screen.getByRole("button", { name: "Give it to billing" }));
    await waitFor(() => expect(sent(seen, "PATCH")).toEqual({ agent_id: "a2" }));
  });

  it("is only read without channel:write", async () => {
    brain({ ...team([]), ...agents, ...listed(support) });
    at("c1");
    expect(await screen.findByText("triage")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Give it another agent" })).toBeNull();
  });
});

describe("chats", () => {
  it("lists the channel's conversations alone, each opening its own", async () => {
    const seen = brain({
      ...team([]),
      ...listed(support),
      "GET /teams/{id}/sessions": {
        body: {
          items: [
            {
              id: "s1",
              channel_id: "c1",
              provider_ref: "#finance",
              kind: "group",
              status: "open",
              started_at: STAMP,
              last_message_at: STAMP,
              channel_name: "support",
              participant: null,
              last_message: "the invoices",
              latest_run_status: null,
            },
          ],
        },
      },
    });
    at("c1", "chats");
    expect(await screen.findByRole("link", { name: "#finance" })).toHaveAttribute(
      "href",
      "/ui/sessions/s1",
    );
    expect(seen.find((s) => s.path.includes("/sessions"))?.path).toContain("channel_id=c1");
    expect(screen.getByRole("link", { name: "Sessions" })).toHaveAttribute(
      "href",
      "/ui/sessions?channel=c1",
    );
  });

  it("says when there are none yet", async () => {
    brain({ ...team([]), ...listed(support), "GET /teams/{id}/sessions": { body: { items: [] } } });
    at("c1", "chats");
    expect(await screen.findByText("No chats yet")).toBeInTheDocument();
  });
});

describe("people", () => {
  const people = {
    "GET /teams/{id}/members": { body: { items: [] } },
    "GET /teams/{id}/channels/{channelID}/senders/pending": {
      body: {
        items: [
          {
            sender_ref: "U04QK",
            sender_name: "Priya R.",
            seen_count: 4,
            first_seen: STAMP,
            last_seen: STAMP,
          },
        ],
      },
    },
    "GET /teams/{id}/channels/{channelID}/senders": {
      body: {
        items: [
          {
            sender_ref: "U01AA",
            user_id: "u1",
            created_at: STAMP,
            name: "Asha Menon",
            channel_user: true,
            role: "admin",
            last_spoke_at: STAMP,
          },
          {
            sender_ref: "U02BB",
            user_id: "u2",
            created_at: STAMP,
            name: "Rahul Iyer",
            channel_user: true,
            role: "member",
            last_spoke_at: null,
          },
        ],
      },
    },
  };

  it("shows who waits on this channel and who is let in, with Let in for an approver", async () => {
    brain({ ...team(["channel:read", "sender:approve"]), ...listed(support), ...people });
    at("c1", "people");
    expect(await screen.findByText("Priya R.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Let in" })).toHaveAttribute("href", "/ui/approvals");
    expect(await screen.findByText("Asha Menon")).toBeInTheDocument();
  });

  it("says when each let in last spoke here, and who never has", async () => {
    brain({ ...team(["channel:read"]), ...listed(support), ...people });
    at("c1", "people");
    const table = await screen.findByRole("table", { name: "Let in on support" });
    const [asha, rahul] = within(table).getAllByRole("row").slice(1) as [HTMLElement, HTMLElement];
    expect(
      within(asha)
        .getAllByRole("time")
        .map((t) => t.getAttribute("datetime")),
    ).toEqual([STAMP, STAMP]);
    expect(within(rahul).getByText("Never spoke")).toBeInTheDocument();
  });

  it("is not read, and says what it takes, without channel:read", async () => {
    const seen = brain({ ...team([]), ...listed(support), ...people });
    at("c1", "people");
    expect(await screen.findByText(/channel:read/)).toBeInTheDocument();
    expect(seen.some((s) => s.path.includes("/senders"))).toBe(false);
  });
});

describe("a channel's page and a conversation's, in one session", () => {
  const ME = "user-me";
  const dash = { ...support, id: "dash", provider: "dashboard", name: "Dashboard" };
  const chat = chatOn({
    channel_id: "dash",
    provider_ref: `${ME}:first`,
    user_id: ME,
    channel_name: "Dashboard",
  });

  // Both read the team's channels under one key: each must find the shape it
  // expects, whichever page read them first.
  it("share the team's channels, from the channel to the conversation and back", async () => {
    brain({
      ...team(["run:write", "session:read_all"]),
      ...listed(dash),
      "GET /whoami": { body: { id: ME, subject: "me" } },
      "GET /teams/{id}/members": { body: { items: [] } },
      "GET /teams/{id}/sessions": { body: { items: [chat] } },
      "GET /teams/{id}/sessions/{sid}": { body: chat },
      "GET /teams/{id}/sessions/{sid}/events": { stream: feed().stream },
      "GET /teams/{id}/sessions/{sid}/attachments": { body: { items: [] } },
      "GET /teams/{id}/sessions/{sid}/runs": { body: { items: [] } },
    });
    const router = showAt("/ui/channels/dash?tab=chats", [
      ["/ui/channels/$channelId", Route],
      ["/ui/sessions/$sessionId", SessionRoute],
    ]);
    await screen.findByRole("heading", { name: "Dashboard" });
    await userEvent.click(await screen.findByRole("link", { name: `${ME}:first` }));
    // The conversation knows it is the reader's own on the dashboard, so it may be answered.
    expect(await screen.findByRole("textbox", { name: "Reply" })).toBeInTheDocument();
    router.history.back();
    expect(await screen.findByRole("heading", { name: "Dashboard" })).toBeInTheDocument();
  });
});

describe("a channel's tabs", () => {
  it("are bots first where there are bots, else settings first; the dashboard's has no People", () => {
    for (const p of ["slack", "telegram", "whatsapp"]) {
      expect(tabsOf(p)).toEqual(["bots", "people", "chats", "settings"]);
    }
    expect(tabsOf("custom")).toEqual(["settings", "chats", "people"]);
    expect(tabsOf("dashboard")).toEqual(["settings", "chats"]);
    expect(tabsOf("device")).toEqual(["bots", "chats", "settings"]);
  });

  it("show no count on Bots when the brain did not count them", async () => {
    const { bot_count: _n, ...uncounted } = { ...support, provider: "slack", name: "Acme Slack" };
    brain({ ...team([]), ...listed(uncounted), ...BOTS });
    at("c1");
    expect(await screen.findByRole("tab", { name: "Bots" })).toBeInTheDocument();
  });
});

describe("while a channel's page is read", () => {
  const hangs = () => new Promise<never>(() => {});

  it("says so for the channel, then for each tab, by name", async () => {
    brain({ ...team([]), "GET /teams/{id}/channels": hangs });
    at("c1");
    expect(await screen.findByRole("status", { name: "Loading the channel" })).toBeInTheDocument();
  });

  it.each([
    ["chats", "GET /teams/{id}/sessions", "Loading chats"],
    [
      "people",
      "GET /teams/{id}/channels/{channelID}/senders/pending",
      "Loading who waits on support",
    ],
    ["people", "GET /teams/{id}/channels/{channelID}/senders", "Loading who is let in on support"],
  ])("says so on %s while %s is read", async (tab, route, name) => {
    brain({
      ...team(["channel:read"]),
      ...listed(support),
      "GET /teams/{id}/members": { body: { items: [] } },
      "GET /teams/{id}/sessions": { body: { items: [] } },
      "GET /teams/{id}/channels/{channelID}/senders/pending": { body: { items: [] } },
      "GET /teams/{id}/channels/{channelID}/senders": { body: { items: [] } },
      [route]: hangs,
    });
    at("c1", tab);
    expect(await screen.findByRole("status", { name })).toBeInTheDocument();
  });

  it("says when its channel is past the pages it reads", async () => {
    let n = 0;
    brain({
      ...team([]),
      "GET /teams/{id}/channels": () => {
        n++;
        return { body: { items: [{ ...support, id: `c${n}` }], next_cursor: `x${n}` } };
      },
    });
    at("far");
    expect(await screen.findByText(/more channels than the dashboard reads/)).toBeInTheDocument();
    expect(n).toBe(MAX_PAGES);
  });
});

describe("people, a page at a time", () => {
  const waiter = (n: number) => ({
    sender_ref: `U${n}`,
    sender_name: `Waiter ${n}`,
    seen_count: 1,
    first_seen: STAMP,
    last_seen: STAMP,
  });

  it("reads the next page of who waits when asked, after the first", async () => {
    brain({
      ...team(["channel:read"]),
      ...listed(support),
      "GET /teams/{id}/members": { body: { items: [] } },
      "GET /teams/{id}/channels/{channelID}/senders/pending": (s) =>
        s.path.includes("cursor=p2")
          ? { body: { items: [waiter(2)] } }
          : { body: { items: [waiter(1)], next_cursor: "p2" } },
      "GET /teams/{id}/channels/{channelID}/senders": { body: { items: [] } },
    });
    at("c1", "people");
    expect(await screen.findByText("Waiter 1")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: /Waiting · 1\+/ })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByText("Waiter 2")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Waiting · 2" })).toBeInTheDocument();
  });

  // Each list is read on its own: one failing says so in its place, and
  // trying again reads that one alone.
  it("says one list failed, and reads it alone again", async () => {
    let failing = true;
    const seen = brain({
      ...team(["channel:read"]),
      ...listed(support),
      "GET /teams/{id}/members": { body: { items: [] } },
      "GET /teams/{id}/channels/{channelID}/senders/pending": () =>
        failing ? { status: 500, text: "the queue is down" } : { body: { items: [waiter(1)] } },
      "GET /teams/{id}/channels/{channelID}/senders": {
        body: {
          items: [
            {
              sender_ref: "U01AA",
              user_id: "u1",
              created_at: STAMP,
              name: "Asha Menon",
              channel_user: true,
            },
          ],
        },
      },
    });
    at("c1", "people");
    expect(await screen.findByText(/the queue is down/)).toBeInTheDocument();
    expect(await screen.findByText("Asha Menon")).toBeInTheDocument();
    const lets = () => seen.filter((s) => /\/senders(\?|$)/.test(s.path)).length;
    const before = lets();

    failing = false;
    await userEvent.click(screen.getByRole("button", { name: /try again/i }));
    expect(await screen.findByText("Waiter 1")).toBeInTheDocument();
    expect(lets()).toBe(before);
  });
});

describe("who is let in, a page at a time", () => {
  const letIn = (n: number) => ({
    sender_ref: `L${n}`,
    user_id: `u${n}`,
    created_at: STAMP,
    name: `Let in ${n}`,
    channel_user: true,
  });
  const quiet = {
    "GET /teams/{id}/members": { body: { items: [] } },
    "GET /teams/{id}/channels/{channelID}/senders/pending": { body: { items: [] } },
  };

  it("reads the next page when asked, after the first", async () => {
    brain({
      ...team(["channel:read"]),
      ...listed(support),
      ...quiet,
      "GET /teams/{id}/channels/{channelID}/senders": (s) =>
        s.path.includes("cursor=n2")
          ? { body: { items: [letIn(2)] } }
          : { body: { items: [letIn(1)], next_cursor: "n2" } },
    });
    at("c1", "people");
    expect(await screen.findByText("Let in 1")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByText("Let in 2")).toBeInTheDocument();
    expect(screen.getByText("Let in 1")).toBeInTheDocument();
  });

  it("says it failed alone, and reads it alone again", async () => {
    let down = true;
    const seen = brain({
      ...team(["channel:read"]),
      ...listed(support),
      ...quiet,
      "GET /teams/{id}/channels/{channelID}/senders": () =>
        down ? { status: 500, text: "the list is down" } : { body: { items: [letIn(1)] } },
    });
    at("c1", "people");
    // A polite status, as every failed read on the page is: never an alert.
    const why = (await screen.findByText(/Couldn't load who is let in on support/)).closest(
      "[role=status]",
    ) as HTMLElement;
    expect(why).toHaveTextContent("the list is down");
    expect(screen.queryAllByRole("alert")).toEqual([]);
    expect(screen.getByText("Nobody is waiting on this channel.")).toBeInTheDocument();
    const pending = () => seen.filter((x) => x.path.includes("/senders/pending")).length;
    const before = pending();

    down = false;
    await userEvent.click(within(why).getByRole("button", { name: /try again/i }));
    expect(await screen.findByText("Let in 1")).toBeInTheDocument();
    expect(pending()).toBe(before);
    // Focus goes to the list it read, never to the page.
    expect(document.activeElement).not.toBe(document.body);
    expect(document.activeElement).toContainElement(screen.getByText("Let in 1"));
  });
});

describe("a channel just disconnected", () => {
  // It leaves the cached list before the page leaves for the list, so the
  // list never offers it while it is read again. What the leaving page shows
  // is the next test's.
  it("is not listed while the list is read again", async () => {
    let reads = 0;
    brain({
      ...team(["channel:write"]),
      "GET /teams/{id}/channels": () =>
        ++reads === 1 ? { body: { items: [support] } } : new Promise<never>(() => {}),
      "DELETE /teams/{id}/channels/{channelID}": { status: 204 },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const router = showAt(
      "/ui/channels/c1",
      [
        ["/ui/channels/$channelId", Route],
        ["/ui/channels/", ListRoute],
      ],
      false,
      client,
    );
    await userEvent.click(await screen.findByRole("button", { name: /^disconnect$/i }));
    const confirm = await screen.findByRole("dialog", { name: "Disconnect support?" });
    await userEvent.click(within(confirm).getByRole("button", { name: /^disconnect$/i }));
    await waitFor(() => expect(router.state.location.pathname).toMatch(/^\/ui\/channels\/?$/));
    expect(client.getQueryData<Every<ListedChannel>>(teamChannelsKey(TEAM))?.items).toEqual([]);
    expect(await screen.findByText("No channels yet")).toBeInTheDocument();
  });
});

describe("a channel being disconnected, while the list loads", () => {
  // However long the list takes to open, the page that is leaving keeps
  // showing the channel it disconnected, never that it is missing.
  it.each([
    ["custom", support],
    ["slack", { ...support, provider: "slack", bot_count: 1 }],
  ])("keeps showing the %s channel until the list is open", async (_, channel) => {
    brain({
      ...team(["channel:write"]),
      ...listed(channel),
      ...BOTS,
      "DELETE /teams/{id}/channels/{channelID}": { status: 204 },
    });
    showAt("/ui/channels/c1?tab=settings", [
      ["/ui/channels/$channelId", Route],
      ["/ui/channels/", heldRoute("/ui/channels/")],
    ]);
    await userEvent.click(await screen.findByRole("button", { name: /^disconnect$/i }));
    const confirm = await screen.findByRole("dialog", { name: "Disconnect support?" });
    await userEvent.click(within(confirm).getByRole("button", { name: /^disconnect$/i }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByRole("heading", { name: "support" })).toBeInTheDocument();
    expect(screen.queryByText("This channel isn't in the team")).toBeNull();
    // Nothing on it can be used while it goes: no tabs, no Disconnect.
    expect(screen.getByRole("status")).toHaveTextContent("Disconnected support.");
    expect(screen.queryByRole("tab")).toBeNull();
    expect(screen.queryByRole("button", { name: /disconnect/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /add a bot/i })).toBeNull();
    // A way on, should opening the list stall.
    expect(
      within(screen.getByRole("status")).getByRole("link", { name: "the team's channels" }),
    ).toHaveAttribute("href", "/ui/channels");
  });
});

describe("a channel's tabs, as shown", () => {
  it.each([
    ["custom", ["Settings", "Chats", "People"]],
    ["slack", ["Bots 1", "People", "Chats", "Settings"]],
  ])("are in order on %s", async (provider, names) => {
    brain({ ...team([]), ...listed({ ...support, provider, bot_count: 1 }), ...BOTS });
    at("c1");
    await screen.findByRole("heading", { name: "support" });
    expect(screen.getAllByRole("tab").map((t) => t.textContent)).toEqual(names);
    for (const name of names) expect(screen.getByRole("tab", { name })).toBeInTheDocument();
  });
});

describe("a conversation's page, then its channel's", () => {
  const ME = "user-me";
  const dash = { ...support, id: "dash", provider: "dashboard", name: "Dashboard" };
  const chat = chatOn({
    channel_id: "dash",
    provider_ref: `${ME}:first`,
    user_id: ME,
    channel_name: "Dashboard",
  });

  it("finds the channel the conversation read first", async () => {
    brain({
      ...team(["run:write", "session:read_all"]),
      ...listed(dash),
      "GET /whoami": { body: { id: ME, subject: "me" } },
      "GET /teams/{id}/members": { body: { items: [] } },
      "GET /teams/{id}/sessions": { body: { items: [chat] } },
      "GET /teams/{id}/sessions/{sid}": { body: chat },
      "GET /teams/{id}/sessions/{sid}/events": { stream: feed().stream },
      "GET /teams/{id}/sessions/{sid}/attachments": { body: { items: [] } },
      "GET /teams/{id}/sessions/{sid}/runs": { body: { items: [] } },
    });
    const router = showAt("/ui/sessions/s9", [
      ["/ui/channels/$channelId", Route],
      ["/ui/sessions/$sessionId", SessionRoute],
    ]);
    expect(await screen.findByRole("textbox", { name: "Reply" })).toBeInTheDocument();
    await router.navigate({ to: "/ui/channels/$channelId", params: { channelId: "dash" } });
    expect(await screen.findByRole("heading", { name: "Dashboard" })).toBeInTheDocument();
  });
});

describe("a channel's page, to a screen reader", () => {
  it.each(["bots", "people", "chats", "settings"])(
    "has nothing axe finds wrong on %s",
    async (tab) => {
      // Every tab with something in it, so its rows and controls are checked too.
      const slack = { ...support, provider: "slack", name: "Acme Slack", bot_count: 1 };
      brain({
        ...team([
          "channel:write",
          "channel:read",
          "sender:approve",
          "membership:write",
          "session:read_all",
        ]),
        ...listed(slack),
        "GET /teams/{id}/channels/{channelID}/bots": {
          body: {
            items: [
              {
                id: "c1",
                channel_id: "c1",
                team_id: TEAM,
                provider: "slack",
                name: "Scout",
                agent_id: "a1",
                agent_name: "Scout",
                answers_in: "everywhere",
                trigger_word: null,
                bot_ref: null,
                first: true,
                created_at: STAMP,
              },
            ],
          },
        },
        "GET /teams/{id}/agents": { body: { items: [{ id: "a1", name: "Scout" }] } },
        "GET /teams/{id}/members": { body: { items: [] } },
        "GET /teams/{id}/sessions": {
          body: {
            items: [chatOn({ channel_name: "Acme Slack" })],
          },
        },
        "GET /teams/{id}/channels/{channelID}/senders/pending": {
          body: {
            items: [
              {
                sender_ref: "U04QK",
                sender_name: "Priya R.",
                seen_count: 4,
                first_seen: STAMP,
                last_seen: STAMP,
              },
            ],
          },
        },
        "GET /teams/{id}/channels/{channelID}/senders": {
          body: {
            items: [
              {
                sender_ref: "U01AA",
                user_id: "u1",
                created_at: STAMP,
                name: "Asha",
                role: "guest",
              },
            ],
          },
        },
      });
      at("c1", tab);
      await screen.findByRole("heading", { name: "Acme Slack" });
      await waitFor(() => expect(screen.queryByRole("status", { name: /^Loading/ })).toBeNull());
      expect(await axeProblems()).toEqual([]);
    },
  );
});

describe("a channel's page, read again", () => {
  // Only the named read fails after its first: what it read stays, never an
  // error in its place, as a sheet or a dialog open on it would go with it,
  // and a line above says it could not be refreshed.
  it.each([
    ["chats", "GET /teams/{id}/channels", "Chairs for the new floor", "the team's channels"],
    ["chats", "GET /teams/{id}/sessions", "Chairs for the new floor", "the chats of support"],
    [
      "people",
      "GET /teams/{id}/channels/{channelID}/senders/pending",
      "Priya R.",
      "who waits on support",
    ],
    [
      "people",
      "GET /teams/{id}/channels/{channelID}/senders",
      "Asha Menon",
      "who is let in on support",
    ],
  ])("keeps %s when %s fails", async (tab, route, shown, what) => {
    const chat = chatOn();
    const bodies: Record<string, object> = {
      "GET /teams/{id}/channels": { items: [support] },
      "GET /teams/{id}/members": { items: [] },
      "GET /teams/{id}/sessions": { items: [chat] },
      "GET /teams/{id}/channels/{channelID}/senders/pending": {
        items: [
          {
            sender_ref: "U04QK",
            sender_name: "Priya R.",
            seen_count: 4,
            first_seen: STAMP,
            last_seen: STAMP,
          },
        ],
      },
      "GET /teams/{id}/channels/{channelID}/senders": {
        items: [
          {
            sender_ref: "U01AA",
            user_id: "u1",
            created_at: STAMP,
            name: "Asha Menon",
            channel_user: true,
          },
        ],
      },
    };
    let reads = 0;
    const routes = Object.fromEntries(
      Object.entries(bodies).map(([r, body]) => [
        r,
        r === route
          ? () => (++reads === 1 ? { body } : { status: 500, text: "the database went away" })
          : { body },
      ]),
    );
    brain({ ...team(["channel:read", "session:read_all"]), ...routes });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    showAt(`/ui/channels/c1?tab=${tab}`, [["/ui/channels/$channelId", Route]], false, client);
    expect(await screen.findByText(shown)).toBeInTheDocument();

    await act(() => client.refetchQueries());
    await waitFor(() => expect(failedLines()).not.toEqual([]));
    expect(reads).toBeGreaterThan(1);
    expect(screen.getByText(shown)).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "support" })).toBeInTheDocument();
    const said = failedLines();
    expect(said).toEqual([expect.stringContaining(`Couldn't refresh ${what}`)]);
    expect(said[0]).toContain("the database went away");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.queryByText(/^Couldn't load/)).toBeNull();
  });
});

describe("a channel's dialogs, to a screen reader", () => {
  it("has nothing axe finds wrong in Disconnect, or editing and removing someone let in", async () => {
    stubScroll();
    brain({
      ...team(["channel:write", "channel:read", "sender:approve", "membership:write"]),
      ...listed(support),
      "GET /teams/{id}/members": { body: { items: [] } },
      "GET /teams/{id}/channels/{channelID}/senders/pending": { body: { items: [] } },
      "GET /teams/{id}/channels/{channelID}/senders": {
        body: {
          items: [
            {
              sender_ref: "U01AA",
              user_id: "u1",
              created_at: STAMP,
              name: "Asha",
              role: "guest",
              channel_user: true,
            },
          ],
        },
      },
    });
    at("c1");
    await userEvent.click(await screen.findByRole("button", { name: /^disconnect$/i }));
    await screen.findByRole("dialog", { name: "Disconnect support?" });
    expect(await axeProblems()).toEqual([]);
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    await userEvent.click(screen.getByRole("tab", { name: "People" }));
    await userEvent.click(await screen.findByRole("button", { name: "Edit U01AA" }));
    await screen.findByRole("dialog");
    expect(await axeProblems()).toEqual([]);
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    await userEvent.click(screen.getByRole("button", { name: "Remove U01AA" }));
    await screen.findByRole("dialog", { name: "Stop letting U01AA in on support?" });
    expect(await axeProblems()).toEqual([]);
  });
});

describe("a refresh that failed, tried again", () => {
  // Try again reads that list alone; once it works the line goes, the new
  // rows show, and focus moves to them rather than to nowhere.
  it("reads that list alone, then shows what it read", async () => {
    let down = false;
    let channelReads = 0;
    brain({
      ...team(["session:read_all"]),
      "GET /teams/{id}/channels": () => {
        channelReads++;
        return { body: { items: [support] } };
      },
      "GET /teams/{id}/sessions": () =>
        down
          ? { status: 500, text: "the database went away" }
          : { body: { items: [chatOn({ provider_ref: "Second" })] } },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    showAt("/ui/channels/c1?tab=chats", [["/ui/channels/$channelId", Route]], false, client);
    await screen.findByRole("link", { name: "Second" });
    down = true;
    await act(() => client.refetchQueries({ queryKey: ["sessions"] }));
    await waitFor(() => expect(failedLines()).toHaveLength(1));
    const before = channelReads;

    down = false;
    const retry = screen.getByRole("button", { name: /try again/i });
    retry.focus();
    await userEvent.click(retry);
    await waitFor(() => expect(failedLines()).toEqual([]));
    expect(screen.getByRole("link", { name: "Second" })).toBeInTheDocument();
    expect(channelReads).toBe(before);
    expect(document.activeElement).not.toBe(document.body);
  });
});

describe("people, when the team's members can't be read", () => {
  it("says so, and still says whom each sender speaks as", async () => {
    brain({
      ...team(["channel:read"]),
      ...listed(support),
      "GET /teams/{id}/members": { status: 500, text: "the directory is down" },
      "GET /teams/{id}/channels/{channelID}/senders/pending": { body: { items: [] } },
      "GET /teams/{id}/channels/{channelID}/senders": {
        body: {
          items: [{ sender_ref: "U01AA", user_id: "u1", subject: "asha-1", created_at: STAMP }],
        },
      },
    });
    at("c1", "people");
    expect(await screen.findByText("asha-1")).toBeInTheDocument();
    expect(failedLines()).toEqual([
      expect.stringContaining("Couldn't read the team's members, who senders speak as."),
    ]);
  });
});

describe("more chats, when they can't be read", () => {
  it("says so under the first page, which stays, and reads that page alone again", async () => {
    let down = true;
    const seen = brain({
      ...team(["session:read_all"]),
      ...listed(support),
      "GET /teams/{id}/sessions": (s) =>
        s.path.includes("cursor=p2")
          ? down
            ? { status: 500, text: "the second page is down" }
            : { body: { items: [chatOn({ id: "s10", provider_ref: "Page two" })] } }
          : { body: { items: [chatOn({ provider_ref: "Page one" })], next_cursor: "p2" } },
    });
    at("c1", "chats");
    await screen.findByRole("link", { name: "Page one" });
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    await waitFor(() =>
      expect(failedLines()).toEqual([
        "Couldn't load the next page; Load more tries again. The brain said: the second page is down.",
      ]),
    );
    expect(screen.getByRole("link", { name: "Page one" })).toBeInTheDocument();
    // One way to try again, not two that do the same.
    expect(screen.queryByRole("button", { name: /try again/i })).toBeNull();
    const firstPages = () =>
      seen.filter((x) => x.path.includes("/sessions") && !x.path.includes("cursor")).length;
    const before = firstPages();

    down = false;
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByRole("link", { name: "Page two" })).toBeInTheDocument();
    expect(failedLines()).toEqual([]);
    expect(firstPages()).toBe(before);
    // The last page took Load more away: focus is on the line saying so.
    expect(document.activeElement).toBe(screen.getByText("End of list"));
  });
});

describe("a channel's page with the brain down", () => {
  // Every read fails again at once: each says so politely, one line each,
  // and none of them is an alert read out over the rest.
  it("says each failure once, as a status, never an alert", async () => {
    let down = false;
    const fail = (body: object) => () =>
      down ? { status: 500, text: "the brain is down" } : { body };
    brain({
      ...team(["channel:read", "session:read_all"]),
      "GET /teams/{id}/channels": fail({ items: [support] }),
      "GET /teams/{id}/members": fail({ items: [] }),
      "GET /teams/{id}/channels/{channelID}/senders/pending": fail({ items: [] }),
      "GET /teams/{id}/channels/{channelID}/senders": fail({ items: [] }),
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    showAt("/ui/channels/c1?tab=people", [["/ui/channels/$channelId", Route]], false, client);
    await screen.findByText("Nobody is waiting on this channel.");
    down = true;
    await act(() => client.refetchQueries());
    await waitFor(() => expect(failedLines()).toHaveLength(4));
    expect(failedLines()).toHaveLength(4);
    expect(screen.queryAllByRole("alert")).toEqual([]);
    expect(await axeProblems()).toEqual([]);
  });
});

describe("a channel not in the team, read again", () => {
  it("says the team's channels couldn't be refreshed", async () => {
    let down = false;
    brain({
      ...team([]),
      "GET /teams/{id}/channels": () =>
        down ? { status: 500, text: "the brain is down" } : { body: { items: [support] } },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    showAt("/ui/channels/gone", [["/ui/channels/$channelId", Route]], false, client);
    expect(await screen.findByText("This channel isn't in the team")).toBeInTheDocument();
    down = true;
    await act(() => client.refetchQueries());
    await waitFor(() => expect(failedLines()).not.toEqual([]));
    expect(failedLines()).toEqual([
      expect.stringContaining("Couldn't refresh the team's channels"),
    ]);
  });
});

describe("more of a channel's people, when they can't be read", () => {
  const quiet = {
    "GET /teams/{id}/members": { body: { items: [] } },
    "GET /teams/{id}/channels/{channelID}/senders/pending": { body: { items: [] } },
    "GET /teams/{id}/channels/{channelID}/senders": { body: { items: [] } },
  };
  let down = true;
  const paged = (first: object, next: object) => (s: { path: string }) =>
    s.path.includes("cursor=p2")
      ? down
        ? { status: 500, text: "page two is down" }
        : { body: { items: [next] } }
      : { body: { items: [first], next_cursor: "p2" } };

  // Each list's next page fails on its own: its first page stays, the line
  // says so, and Load more reads that page alone again.
  it.each([
    [
      "who waits",
      "GET /teams/{id}/channels/{channelID}/senders/pending",
      { sender_ref: "W1", sender_name: "Waits one", first_seen: STAMP, seen_count: 1 },
      { sender_ref: "W2", sender_name: "Waits two", first_seen: STAMP, seen_count: 1 },
      "Waits one",
      "Waits two",
    ],
    [
      "who is let in",
      "GET /teams/{id}/channels/{channelID}/senders",
      {
        sender_ref: "L1",
        user_id: "u1",
        created_at: STAMP,
        name: "Let in one",
        channel_user: true,
      },
      {
        sender_ref: "L2",
        user_id: "u2",
        created_at: STAMP,
        name: "Let in two",
        channel_user: true,
      },
      "Let in one",
      "Let in two",
    ],
  ])("says so for %s, and reads only that page again", async (_, route, first, next, one, two) => {
    down = true;
    const seen = brain({
      ...team(["channel:read"]),
      ...listed(support),
      ...quiet,
      [route]: paged(first, next),
    });
    at("c1", "people");
    expect(await screen.findByText(one)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    await waitFor(() =>
      expect(failedLines()).toEqual([
        "Couldn't load the next page; Load more tries again. The brain said: page two is down.",
      ]),
    );
    expect(screen.getByText(one)).toBeInTheDocument();
    const path = route.replace("GET ", "");
    const firsts = () =>
      seen.filter(
        (x) =>
          !x.path.includes("cursor") &&
          (path.endsWith("/pending")
            ? x.path.includes("/senders/pending")
            : /\/senders(\?|$)/.test(x.path)),
      ).length;
    const before = firsts();
    down = false;
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByText(two)).toBeInTheDocument();
    expect(failedLines()).toEqual([]);
    expect(firsts()).toBe(before);
  });
});

describe("removing someone let in, on a channel's People", () => {
  // Whoever is removed waits again when they write: this channel's queue is read again.
  it("reads who waits on the channel again", async () => {
    stubScroll();
    const seen = brain({
      ...team(["channel:read", "sender:approve"]),
      ...listed(support),
      "GET /teams/{id}/members": { body: { items: [] } },
      "GET /teams/{id}/channels/{channelID}/senders/pending": { body: { items: [] } },
      "GET /teams/{id}/channels/{channelID}/senders": {
        body: { items: [{ sender_ref: "U01AA", user_id: "u1", created_at: STAMP }] },
      },
      "DELETE /teams/{id}/channels/{channelID}/senders": { status: 204 },
    });
    at("c1", "people");
    await userEvent.click(await screen.findByRole("button", { name: "Remove U01AA" }));
    const confirm = await screen.findByRole("dialog", {
      name: "Stop letting U01AA in on support?",
    });
    await userEvent.click(within(confirm).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const removed = seen.findIndex((x) => x.method === "DELETE");
    expect(removed).toBeGreaterThan(-1);
    await waitFor(() =>
      expect(
        seen
          .slice(removed)
          .some((x) => x.path.startsWith(`/teams/${TEAM}/channels/c1/senders/pending`)),
      ).toBe(true),
    );
  });
});

describe("a channel disconnected, when the move to the list fails", () => {
  // The page stays on its leaving line, whose link is the way on; the list is
  // read again all the same, and nothing is left unhandled.
  it("keeps the leaving line and its link, and reads the list again", async () => {
    let reads = 0;
    brain({
      ...team(["channel:write"]),
      "GET /teams/{id}/channels": () => {
        reads++;
        return { body: { items: [support] } };
      },
      "DELETE /teams/{id}/channels/{channelID}": { status: 204 },
    });
    const router = showAt("/ui/channels/c1?tab=settings", [["/ui/channels/$channelId", Route]]);
    await userEvent.click(await screen.findByRole("button", { name: /^disconnect$/i }));
    const confirm = await screen.findByRole("dialog", { name: "Disconnect support?" });
    const move = vi.spyOn(router, "navigate").mockRejectedValueOnce(new Error("the move failed"));
    onTestFinished(() => move.mockRestore());
    const before = reads;
    await userEvent.click(within(confirm).getByRole("button", { name: /^disconnect$/i }));
    await waitFor(() => expect(reads).toBeGreaterThan(before));
    expect(move).toHaveBeenCalledOnce();
    expect(screen.getByRole("status")).toHaveTextContent("Disconnected support.");
    expect(
      within(screen.getByRole("status")).getByRole("link", { name: "the team's channels" }),
    ).toBeInTheDocument();
  });
});

describe("a channel's empty people lists, read again", () => {
  // Nobody waiting and nobody let in, then a refresh that fails: each list
  // says so above its own empty line.
  it("says each refresh failed above its empty line", async () => {
    let down = false;
    const failing = () =>
      down ? { status: 500, text: "the brain is down" } : { body: { items: [] } };
    brain({
      ...team(["channel:read"]),
      ...listed(support),
      "GET /teams/{id}/members": { body: { items: [] } },
      "GET /teams/{id}/channels/{channelID}/senders/pending": failing,
      "GET /teams/{id}/channels/{channelID}/senders": failing,
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    showAt("/ui/channels/c1?tab=people", [["/ui/channels/$channelId", Route]], false, client);
    const waiting = await screen.findByText("Nobody is waiting on this channel.");
    const letIn = await screen.findByText("No one has been let in on this channel.");
    down = true;
    await act(() => client.refetchQueries({ queryKey: ["pending"] }));
    await act(() => client.refetchQueries({ queryKey: ["approved"] }));
    await waitFor(() => expect(failedLines()).toHaveLength(2));
    const lines = screen
      .getAllByRole("status")
      .filter((x) => x.textContent?.startsWith("Couldn't"));
    expect(lines).toHaveLength(2);
    const [first, second] = lines as [HTMLElement, HTMLElement];
    expect(first).toHaveTextContent("Couldn't refresh who waits on support");
    expect(second).toHaveTextContent("Couldn't refresh who is let in on support");
    // Each above its own list's empty line, which stays.
    expect(first.compareDocumentPosition(waiting) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(second.compareDocumentPosition(letIn) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(waiting.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});

describe("renaming a channel", () => {
  const bot = { ...support, provider: "telegram", name: "Support TG" };

  it("sends the new name alone, trimmed, and shows it", async () => {
    let name = "Support TG";
    const seen = brain({
      ...team(["channel:write"]),
      "GET /teams/{id}/channels": () => ({ body: { items: [{ ...bot, name }] } }),
      "PATCH /teams/{id}/channels/{cid}": () => {
        name = "Orders bot";
        return { body: { ...bot, name } };
      },
      ...BOTS,
    });
    at("c1", "settings");
    await userEvent.click(await screen.findByRole("button", { name: "Rename" }));
    const dialog = await screen.findByRole("dialog");
    const box = within(dialog).getByLabelText("Name");
    await userEvent.clear(box);
    await userEvent.type(box, "  Orders bot ");
    await userEvent.click(within(dialog).getByRole("button", { name: "Rename" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(sent(seen, "PATCH")).toEqual({ name: "Orders bot" });
    expect(await screen.findByRole("heading", { name: "Orders bot" })).toBeInTheDocument();
  });

  it("keeps the dialog and says why when the name is taken", async () => {
    brain({
      ...team(["channel:write"]),
      ...listed(bot),
      "PATCH /teams/{id}/channels/{cid}": {
        status: 409,
        text: "a channel with that name already exists",
      },
      ...BOTS,
    });
    at("c1", "settings");
    await userEvent.click(await screen.findByRole("button", { name: "Rename" }));
    const dialog = await screen.findByRole("dialog");
    const box = within(dialog).getByLabelText("Name");
    await userEvent.clear(box);
    await userEvent.type(box, "Acme Slack");
    await userEvent.click(within(dialog).getByRole("button", { name: "Rename" }));

    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      /a channel with that name already exists/,
    );
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("sends nothing for an empty name, or the one it has", async () => {
    const seen = brain({ ...team(["channel:write"]), ...listed(bot), ...BOTS });
    at("c1", "settings");
    await userEvent.click(await screen.findByRole("button", { name: "Rename" }));
    const dialog = await screen.findByRole("dialog");
    const save = within(dialog).getByRole("button", { name: "Rename" });
    expect(save).toBeDisabled();
    await userEvent.clear(within(dialog).getByLabelText("Name"));
    expect(within(dialog).getByText("A channel needs a name.")).toBeInTheDocument();
    expect(save).toBeDisabled();
    await userEvent.type(within(dialog).getByLabelText("Name"), "{Enter}");
    expect(seen.some((s) => s.method === "PATCH")).toBe(false);
  });

  it("holds the dialog while the rename is on its way, and sends it once", async () => {
    let answer: (r: { body: object }) => void = () => {};
    const seen = brain({
      ...team(["channel:write"]),
      ...listed(bot),
      "PATCH /teams/{id}/channels/{cid}": () =>
        new Promise((r) => {
          answer = r;
        }),
      ...BOTS,
    });
    at("c1", "settings");
    await userEvent.click(await screen.findByRole("button", { name: "Rename" }));
    const dialog = await screen.findByRole("dialog");
    const box = within(dialog).getByLabelText("Name");
    await userEvent.clear(box);
    await userEvent.type(box, "Orders bot{Enter}");
    await waitFor(() => expect(seen.filter((s) => s.method === "PATCH")).toHaveLength(1));

    // Escape, Cancel and a second Enter all leave it as it is.
    await userEvent.type(box, "{Enter}");
    await userEvent.keyboard("{Escape}");
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Cancel" })).toBeDisabled();
    expect(seen.filter((s) => s.method === "PATCH")).toHaveLength(1);

    answer({ body: { ...bot, name: "Orders bot" } });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("offers no Rename to a reader, nor on the dashboard's channel", async () => {
    brain({ ...team([]), ...listed(bot), ...BOTS });
    at("c1", "settings");
    expect(await screen.findByText("Name")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Rename" })).toBeNull();
  });

  it("gives the dashboard's channel no name to change", async () => {
    const dash = { ...support, provider: "dashboard", name: "Dashboard" };
    brain({ ...team(["channel:write"]), ...listed(dash) });
    at("c1", "settings");
    await screen.findByRole("heading", { name: "Dashboard" });
    expect(screen.queryByRole("button", { name: "Rename" })).toBeNull();
  });
});

describe("what Slack does not tell the channel's bots", () => {
  const bot = (name: string, missing?: string[]) => ({
    id: `b-${name}`,
    channel_id: "c1",
    provider: "slack",
    name,
    agent_id: "a1",
    agent_name: name,
    answers_in: "everywhere",
    first: true,
    created_at: STAMP,
    missing_scopes: missing,
  });
  const people = (actions: string[], bots: object[]) =>
    brain({
      ...team(actions),
      ...listed({ ...support, provider: "slack" }),
      "GET /teams/{id}/members": { body: { items: [] } },
      "GET /teams/{id}/channels/{channelID}/bots": { body: { items: bots } },
      "GET /teams/{id}/channels/{channelID}/senders/pending": { body: { items: [] } },
      "GET /teams/{id}/channels/{channelID}/senders": { body: { items: [] } },
    });

  it("says which app lacks what, to someone who can change the channel", async () => {
    people(
      ["channel:read", "channel:write"],
      [bot("Scout", ["channels:read", "users:read"]), bot("Ledger", ["users:read"]), bot("Ops")],
    );
    at("c1", "people");
    const note = await screen.findByRole("region", { name: "What Slack does not tell" });
    const [scout, ledger, ...rest] = within(note).getAllByRole("listitem");
    expect(rest).toHaveLength(0);
    expect(scout).toHaveTextContent(
      "Slack does not let Scout's app see who is in a channel. Under OAuth & Permissions, add channels:read and users:read to its bot token scopes, then install it again.",
    );
    expect(ledger).toHaveTextContent("Ledger's app see what people are called");
    expect(note).toHaveTextContent("This goes away within about an hour");
    expect(within(note).getByRole("link", { name: /Open your Slack apps/ })).toHaveAttribute(
      "href",
      "https://api.slack.com/apps",
    );
  });

  it.each([
    ["nothing is missing", ["channel:read", "channel:write"], [bot("Scout")]],
    ["the reader cannot fix it", ["channel:read"], [bot("Scout", ["users:read"])]],
  ])("says nothing when %s", async (_, actions, bots) => {
    people(actions, bots);
    at("c1", "people");
    await screen.findByText("Nobody is waiting on this channel.");
    expect(screen.queryByRole("region", { name: "What Slack does not tell" })).toBeNull();
  });
});
