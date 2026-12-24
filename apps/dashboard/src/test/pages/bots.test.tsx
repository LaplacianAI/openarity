import { QueryClient } from "@tanstack/react-query";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { MAX_PAGES } from "@/api/channels";
import { setToken } from "@/api/token";
import { brain, pageOf, STAMP, showAt, TEAM, team } from "@/test/brain";
import { axeProblems, failedLines, sent, stubScroll } from "@/test/helpers";

const { Route } = await import("@/routes/ui.channels.$channelId");
await pageOf(Route);

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
});

const at = () => showAt("/ui/channels/s1", [["/ui/channels/$channelId", Route]]);

const slack = {
  id: "s1",
  team_id: TEAM,
  provider: "slack",
  name: "Acme Slack",
  last_message_at: STAMP,
  sessions_24h: 1,
  can_reply: true,
  takes_reply_url: false,
  bot_count: 2,
  bot_agents: ["Scout", "Ledger"],
};

function bot(id: string, name: string, agentId: string, extra: object = {}) {
  return {
    id,
    channel_id: "s1",
    team_id: TEAM,
    provider: "slack",
    name,
    agent_id: agentId,
    agent_name: name,
    answers_in: "everywhere",
    trigger_word: null,
    bot_ref: null,
    first: false,
    created_at: STAMP,
    ...extra,
  };
}
const scout = bot("s1", "Scout", "a1", { first: true });
const ledger = bot("b2", "Ledger", "a2", { answers_in: "groups" });

const AGENTS = {
  "GET /teams/{id}/agents": {
    body: {
      items: [
        { id: "a1", name: "Scout" },
        { id: "a2", name: "Ledger" },
        { id: "a3", name: "Billing" },
      ],
    },
  },
};

const routes = (channel: object, bots: object[]) => ({
  "GET /teams/{id}/channels": { body: { items: [channel] } },
  "GET /teams/{id}/channels/{channelID}/bots": { body: { items: bots } },
  ...AGENTS,
});

function rowOf(name: string): HTMLElement {
  const table = screen.getByRole("table", { name: /^bots of/i });
  const cell = within(table).getByText(name, { selector: "span.font-medium" });
  return cell.closest("tr") as HTMLElement;
}

describe("a channel's bots", () => {
  it("lists each bot, its agent and where it answers, the first one marked", async () => {
    brain({ ...team([]), ...routes(slack, [scout, ledger]) });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    expect(within(rowOf("Scout")).getByText("first")).toBeInTheDocument();
    expect(within(rowOf("Ledger")).queryByText("first")).toBeNull();
    expect(within(rowOf("Ledger")).getByText(/only groups/i)).toBeInTheDocument();
    // A reader sees the agent, and nothing to change it or the bot with.
    expect(within(rowOf("Ledger")).queryByRole("button")).toBeNull();
    // Words are WhatsApp's alone.
    expect(screen.queryByRole("columnheader", { name: "Word" })).toBeNull();
  });

  it("shows a WhatsApp bot's word, and none as every other message", async () => {
    const wa = { ...slack, provider: "whatsapp", can_pair: true };
    brain({
      ...team([]),
      ...routes(wa, [
        bot("s1", "Scout", "a1", { provider: "whatsapp", first: true }),
        bot("b2", "Ledger", "a2", { provider: "whatsapp", trigger_word: "@bill" }),
      ]),
    });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    expect(within(rowOf("Ledger")).getByText("@bill")).toBeInTheDocument();
    expect(within(rowOf("Scout")).getByText(/every other message/i)).toBeInTheDocument();
  });

  it("shows the brain's error with a way to try again", async () => {
    brain({
      ...team([]),
      "GET /teams/{id}/channels": { body: { items: [slack] } },
      "GET /teams/{id}/channels/{channelID}/bots": { status: 500, text: "the brain is down" },
    });
    at();
    expect(await screen.findByText(/the brain is down/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /try again/i })).toBeInTheDocument();
  });
});

describe("a bot's agent, changed in place", () => {
  // Picking saves at once, and sends the agent alone: nothing else changes.
  it("saves on pick, sending the agent alone; an agent with a bot here is listed but not picked", async () => {
    stubScroll();
    const seen = brain({
      ...team(["channel:write"]),
      ...routes(slack, [scout, ledger]),
      "PATCH /teams/{id}/channels/{channelID}/bots/{botID}": {
        body: { ...ledger, agent_id: "a3", agent_name: "Billing", connected: false },
      },
    });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    await userEvent.click(within(rowOf("Ledger")).getByRole("button", { name: /speaks for/i }));
    const taken = await screen.findByRole("option", { name: /Scout/ });
    expect(taken).toHaveAttribute("aria-disabled", "true");
    expect(taken).toHaveTextContent("Has a bot here: Scout");
    await userEvent.click(taken);
    expect(seen.some((s) => s.method === "PATCH")).toBe(false);

    await userEvent.click(screen.getByRole("option", { name: /Billing/ }));
    await waitFor(() => expect(sent(seen, "PATCH")).toEqual({ agent_id: "a3" }));
    expect(seen.find((s) => s.method === "PATCH")?.path).toBe(`/teams/${TEAM}/channels/s1/bots/b2`);
  });

  it("keeps the old agent and says why when the brain refuses", async () => {
    stubScroll();
    brain({
      ...team(["channel:write"]),
      ...routes(slack, [scout, ledger]),
      "PATCH /teams/{id}/channels/{channelID}/bots/{botID}": {
        status: 409,
        text: "another bot in this channel already speaks for that agent",
      },
    });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    await userEvent.click(within(rowOf("Ledger")).getByRole("button", { name: /speaks for/i }));
    await userEvent.click(await screen.findByRole("option", { name: /Billing/ }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Ledger still speaks for Ledger: it could not be given Billing. The brain said: another bot in this channel already speaks for that agent",
    );
    expect(within(rowOf("Ledger")).getByRole("button", { name: /speaks for/i })).toHaveTextContent(
      "Ledger",
    );
  });
});

describe("a bot's menu", () => {
  it("keeps the first bot from being removed, and says why", async () => {
    brain({ ...team(["channel:write"]), ...routes(slack, [scout, ledger]) });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    await userEvent.click(screen.getByRole("button", { name: "Scout's actions" }));
    expect(await screen.findByRole("menuitem", { name: /remove/i })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    expect(screen.getByText(/goes only with the channel/i)).toBeInTheDocument();
  });

  it("removes another once confirmed, shows the brain's refusal, and asks once", async () => {
    let refused = true;
    const seen = brain({
      ...team(["channel:write"]),
      ...routes(slack, [scout, ledger]),
      "DELETE /teams/{id}/channels/{channelID}/bots/{botID}": () =>
        refused ? { status: 502, text: "Slack could not be reached" } : { status: 204 },
    });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    await userEvent.click(screen.getByRole("button", { name: "Ledger's actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: /remove/i }));
    const dialog = await screen.findByRole("alertdialog", { name: "Remove Ledger?" });
    expect(dialog).toHaveTextContent(/uninstall its slack app/i);
    expect(seen.some((s) => s.method === "DELETE")).toBe(false);

    await userEvent.click(within(dialog).getByRole("button", { name: "Remove Ledger" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("could not be reached");
    refused = false;
    await userEvent.click(within(dialog).getByRole("button", { name: "Remove Ledger" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(seen.filter((s) => s.method === "DELETE").map((s) => s.path)).toEqual([
      `/teams/${TEAM}/channels/s1/bots/b2`,
      `/teams/${TEAM}/channels/s1/bots/b2`,
    ]);
  });
});

describe("adding a Slack bot", () => {
  const TOKEN = "xoxb-TEST-ONLY";
  const SECRET = "TEST-ONLY-secret";
  const HOOK = "https://hooks.example.com/hooks/slack/b3";

  async function opened() {
    stubScroll();
    await userEvent.click(await screen.findByRole("button", { name: /add a bot/i }));
    return screen.findByRole("dialog", { name: "Add a bot to Acme Slack" });
  }

  it("names the app after the agent, takes both values as passwords, and gives the Request URL after", async () => {
    const seen = brain({
      ...team(["channel:write"]),
      ...routes(slack, [scout, ledger]),
      "POST /teams/{id}/channels/{channelID}/bots": {
        status: 201,
        body: { ...bot("b3", "Billing", "a3"), hook_url: HOOK, connected: false },
      },
    });
    at();
    const sheet = await opened();
    await userEvent.click(within(sheet).getByRole("button", { name: /speaks for/i }));
    expect(await screen.findByRole("option", { name: /Ledger/ })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    await userEvent.click(screen.getByRole("option", { name: /Billing/ }));
    const create = within(sheet).getByRole("link", { name: /create the slack app/i });
    const manifest = JSON.parse(
      new URL(create.getAttribute("href") ?? "").searchParams.get("manifest_json") ?? "{}",
    );
    expect(manifest.display_information.name).toBe("Billing");
    expect(within(sheet).getByLabelText(/^bot token$/i)).toHaveAttribute("type", "password");
    await userEvent.type(within(sheet).getByLabelText(/^bot token$/i), TOKEN);
    await userEvent.type(within(sheet).getByLabelText(/^signing secret$/i), SECRET);
    await userEvent.click(within(sheet).getByRole("button", { name: "Check and add" }));

    const result = await screen.findByRole("dialog", { name: "One step left in Slack" });
    expect(sent(seen, "POST")).toEqual({
      agent_id: "a3",
      credentials: { bot_token: TOKEN },
      signing_secret: SECRET,
    });
    expect(
      within(result).getByRole("button", { name: `Copy the Request URL ${HOOK}` }),
    ).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(TOKEN);
    expect(document.body.textContent).not.toContain(SECRET);
  });

  it("asks for the agent before anything is sent", async () => {
    const seen = brain({ ...team(["channel:write"]), ...routes(slack, [scout]) });
    at();
    const sheet = await opened();
    await userEvent.click(within(sheet).getByRole("button", { name: "Check and add" }));
    expect(await within(sheet).findByRole("alert")).toHaveTextContent(/agent this bot speaks for/);
    expect(seen.some((s) => s.method === "POST")).toBe(false);
  });

  it("keeps the sheet with the brain's reason when Slack's workspace is another", async () => {
    brain({
      ...team(["channel:write"]),
      ...routes(slack, [scout]),
      "POST /teams/{id}/channels/{channelID}/bots": {
        status: 422,
        text: "the token is for another Slack workspace (T0456), not this channel's (T0123)",
      },
    });
    at();
    const sheet = await opened();
    await userEvent.click(within(sheet).getByRole("button", { name: /speaks for/i }));
    await userEvent.click(await screen.findByRole("option", { name: /Billing/ }));
    await userEvent.type(within(sheet).getByLabelText(/^bot token$/i), TOKEN);
    await userEvent.type(within(sheet).getByLabelText(/^signing secret$/i), SECRET);
    await userEvent.click(within(sheet).getByRole("button", { name: "Check and add" }));
    expect(await within(sheet).findByRole("alert")).toHaveTextContent(/another Slack workspace/);
    expect(within(sheet).getByLabelText(/^bot token$/i)).toHaveValue(TOKEN);
  });
});

describe("adding a Telegram bot", () => {
  const tg = { ...slack, provider: "telegram", name: "Support TG" };
  const HOOK = "https://hooks.example.com/hooks/telegram/b3";

  async function added(answer: object) {
    stubScroll();
    const seen = brain({
      ...team(["channel:write"]),
      ...routes(tg, [bot("s1", "Scout", "a1", { provider: "telegram", first: true })]),
      "POST /teams/{id}/channels/{channelID}/bots": { status: 201, body: answer },
    });
    at();
    await userEvent.click(await screen.findByRole("button", { name: /add a bot/i }));
    const sheet = await screen.findByRole("dialog", { name: "Add a bot to Support TG" });
    await userEvent.click(within(sheet).getByRole("button", { name: /speaks for/i }));
    await userEvent.click(await screen.findByRole("option", { name: /Billing/ }));
    await userEvent.type(within(sheet).getByLabelText(/^bot token$/i), "1:TEST");
    await userEvent.click(within(sheet).getByRole("button", { name: "Check and add" }));
    return seen;
  }

  it("says the brain pointed it, with its warning, and shows no secret", async () => {
    const seen = await added({
      ...bot("b3", "Billing", "a3", { provider: "telegram" }),
      hook_url: HOOK,
      connected: true,
      signing_secret: "oawh_NOT_SHOWN",
      warnings: ["The bot's privacy mode hides group messages."],
    });
    const result = await screen.findByRole("dialog", { name: "Billing is added" });
    expect(sent(seen, "POST")).toEqual({ agent_id: "a3", credentials: { bot_token: "1:TEST" } });
    expect(within(result).getByRole("alert")).toHaveTextContent(/privacy mode/);
    expect(result.textContent).not.toContain("oawh_NOT_SHOWN");
    await userEvent.click(within(result).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("shows the secret once, with the command, and asks before closing on it", async () => {
    await added({
      ...bot("b3", "Billing", "a3", { provider: "telegram" }),
      hook_url: HOOK,
      connected: false,
      signing_secret: "oawh_ONCE",
    });
    const result = await screen.findByRole("dialog", { name: "One step left in Telegram" });
    expect(result.textContent).toContain("secret_token=oawh_ONCE");
    expect(result.textContent).not.toContain("1:TEST");
    await userEvent.keyboard("{Escape}");
    expect(await screen.findByText(/can't be shown again once this closes/i)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: /i have stored it/i }));
    await waitFor(() => expect(screen.queryByText(/oawh_ONCE/)).toBeNull());
  });

  // A bot needs nothing more: the sheet closes, and the list is read again.
  it("closes when nothing is left to do", async () => {
    const seen = await added({
      ...bot("b3", "Billing", "a3", { provider: "telegram" }),
      connected: true,
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    // Read again once it is added.
    const posted = seen.findIndex((s) => s.method === "POST");
    expect(seen.slice(posted).some((s) => s.path.endsWith("/bots") && s.method === "GET")).toBe(
      true,
    );
  });
});

describe("adding a WhatsApp bot", () => {
  const wa = { ...slack, provider: "whatsapp", name: "Support line", can_pair: true };
  const bots = [
    bot("s1", "Scout", "a1", { provider: "whatsapp", first: true }),
    bot("b2", "Ledger", "a2", { provider: "whatsapp", trigger_word: "@bill" }),
  ];

  it("checks the word against the number's bots as it is typed, and sends nothing it would refuse", async () => {
    stubScroll();
    const seen = brain({
      ...team(["channel:write"]),
      ...routes(wa, bots),
      "POST /teams/{id}/channels/{channelID}/bots": {
        status: 201,
        body: { ...bot("b3", "Billing", "a3", { provider: "whatsapp" }), connected: false },
      },
    });
    at();
    await userEvent.click(await screen.findByRole("button", { name: /add a bot/i }));
    const sheet = await screen.findByRole("dialog", { name: "Add a bot to Support line" });
    await userEvent.click(within(sheet).getByRole("button", { name: /speaks for/i }));
    await userEvent.click(await screen.findByRole("option", { name: /Billing/ }));
    expect(within(sheet).getByText(/Scout already answers every message/)).toBeInTheDocument();

    const word = within(sheet).getByLabelText(/^trigger word$/i);
    await userEvent.type(word, "@Bill");
    expect(within(sheet).getByText(/could call Ledger too/)).toBeInTheDocument();
    expect(word).toHaveAttribute("aria-invalid", "true");
    await userEvent.click(within(sheet).getByRole("button", { name: "Add" }));
    expect(within(sheet).getByRole("alert")).toHaveTextContent(/could call Ledger too/);
    expect(seen.some((s) => s.method === "POST")).toBe(false);

    await userEvent.clear(word);
    await userEvent.type(word, "@billing");
    await userEvent.click(within(sheet).getByRole("button", { name: "Add" }));
    await waitFor(() =>
      expect(sent(seen, "POST")).toEqual({ agent_id: "a3", trigger_word: "@billing" }),
    );
  });
});

describe("the app's agents", () => {
  const app = { ...slack, provider: "device", name: "Openarity app" };
  const bots = [
    bot("s1", "Openarity app", "a1", { provider: "device", first: true }),
    bot("b2", "Coder", "a2", { provider: "device", trigger_word: "Coder" }),
  ];

  // A chat on the app is one person's own, so nothing asks or says where a
  // bot answers: "only groups" would be a bot that never does.
  it("are names people say, with no choice of where they answer", async () => {
    stubScroll();
    const seen = brain({
      ...team(["channel:write"]),
      ...routes(app, bots),
      "POST /teams/{id}/channels/{channelID}/bots": {
        status: 201,
        body: { ...bot("b3", "Billing", "a3", { provider: "device" }), connected: true },
      },
    });
    at();
    const table = await screen.findByRole("table", { name: "Bots of Openarity app" });
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((h) => h.textContent),
    ).toEqual(["Bot", "Speaks for", "Called", "Added", "Actions"]);
    expect(within(table).getByText("Its agent's name. Hears the rest")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: /add a bot/i }));
    const sheet = await screen.findByRole("dialog", { name: "Add a bot to Openarity app" });
    expect(within(sheet).queryByRole("radio")).toBeNull();
    expect(within(sheet).queryByText("Openarity app · Openarity app")).toBeNull();
    await userEvent.click(within(sheet).getByRole("button", { name: /speaks for/i }));
    await userEvent.click(await screen.findByRole("option", { name: /Billing/ }));
    await userEvent.type(within(sheet).getByLabelText("What people call it"), "Bills");
    await userEvent.click(within(sheet).getByRole("button", { name: "Add" }));
    await waitFor(() =>
      expect(sent(seen, "POST")).toEqual({ agent_id: "a3", trigger_word: "Bills" }),
    );
  });
});

describe("editing a bot", () => {
  it("sends only what changed", async () => {
    stubScroll();
    const seen = brain({
      ...team(["channel:write"]),
      ...routes(slack, [scout, ledger]),
      "PATCH /teams/{id}/channels/{channelID}/bots/{botID}": {
        body: { ...ledger, name: "Bills", connected: false },
      },
    });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    await userEvent.click(screen.getByRole("button", { name: "Ledger's actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: /^edit$/i }));
    const sheet = await screen.findByRole("dialog", { name: "Edit Ledger" });
    expect(within(sheet).getByLabelText(/^bot name$/i)).toHaveValue("Ledger");
    await userEvent.click(within(sheet).getByRole("button", { name: "Save" }));
    expect(within(sheet).getByRole("alert")).toHaveTextContent("Nothing has changed.");
    await userEvent.clear(within(sheet).getByLabelText(/^bot name$/i));
    await userEvent.type(within(sheet).getByLabelText(/^bot name$/i), "Bills");
    await userEvent.click(within(sheet).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent(seen, "PATCH")).toEqual({ name: "Bills" }));
  });

  // A token for a bot the brain could not point leaves the command to run;
  // its secret is kept, and this page never had it.
  it("opens on a new token from the menu, and gives the command when the brain could not point it", async () => {
    stubScroll();
    const tg = { ...slack, provider: "telegram", name: "Support TG" };
    const old = bot("b2", "Ledger", "a2", { provider: "telegram" });
    const seen = brain({
      ...team(["channel:write"]),
      ...routes(tg, [bot("s1", "Scout", "a1", { provider: "telegram", first: true }), old]),
      "PATCH /teams/{id}/channels/{channelID}/bots/{botID}": {
        body: { ...old, hook_url: "https://h/hooks/telegram/b2", connected: false },
      },
    });
    at();
    await screen.findByRole("table", { name: "Bots of Support TG" });
    await userEvent.click(screen.getByRole("button", { name: "Ledger's actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: /replace its token/i }));
    const sheet = await screen.findByRole("dialog", { name: "Edit Ledger" });
    const token = within(sheet).getByLabelText(/^new bot token$/i);
    expect(token).toBeVisible();
    await userEvent.type(token, "2:NEW");
    await userEvent.click(within(sheet).getByRole("button", { name: "Save" }));

    const result = await screen.findByRole("dialog", { name: "One step left in Telegram" });
    expect(sent(seen, "PATCH")).toEqual({ credentials: { bot_token: "2:NEW" } });
    expect(result.textContent).toContain("secret_token=<its signing secret>");
    expect(result.textContent).not.toContain("2:NEW");
  });
});

describe("a channel with no bots", () => {
  const empty = { ...slack, bot_count: 0, bot_agents: [] };

  it("says nothing answers yet, and offers Add a bot to a writer", async () => {
    stubScroll();
    brain({ ...team(["channel:write"]), ...routes(empty, []) });
    at();
    expect(await screen.findByText("No bots yet")).toBeInTheDocument();
    expect(screen.queryByRole("table", { name: /^bots of/i })).toBeNull();
    const adds = screen.getAllByRole("button", { name: /add a bot/i });
    expect(adds).toHaveLength(2);
    await userEvent.click(adds[1] as HTMLElement);
    expect(await screen.findByRole("dialog", { name: "Add a bot to Acme Slack" })).toBeVisible();
  });

  it("offers a reader nothing to add", async () => {
    brain({ ...team([]), ...routes(empty, []) });
    at();
    expect(await screen.findByText("No bots yet")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /add a bot/i })).toBeNull();
  });

  it("says when the list is longer than the page reads", async () => {
    let n = 0;
    brain({
      ...team([]),
      ...routes(slack, []),
      "GET /teams/{id}/channels/{channelID}/bots": () => {
        n++;
        return { body: { items: [bot(`b${n}`, `Bot ${n}`, `a${n}`)], next_cursor: `c${n}` } };
      },
    });
    at();
    expect(await screen.findByRole("note")).toHaveTextContent(
      `Showing the first ${MAX_PAGES} bots: the channel has more than this page reads.`,
    );
    expect(n).toBe(MAX_PAGES);
  });
});

describe("a bot's agent, once changed", () => {
  it("shows the new agent at once, while the list is read again, and saves once", async () => {
    stubScroll();
    let reads = 0;
    const seen = brain({
      ...team(["channel:write"]),
      ...routes(slack, [scout, ledger]),
      // Read again after the save, the list never answers: what the row shows is the save's.
      "GET /teams/{id}/channels/{channelID}/bots": () => {
        reads++;
        return reads === 1 ? { body: { items: [scout, ledger] } } : new Promise(() => {});
      },
      "PATCH /teams/{id}/channels/{channelID}/bots/{botID}": {
        body: { ...ledger, agent_id: "a3", agent_name: "Billing", connected: true },
      },
    });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    await userEvent.click(within(rowOf("Ledger")).getByRole("button", { name: /speaks for/i }));
    await userEvent.click(await screen.findByRole("option", { name: /Billing/ }));
    await waitFor(() => expect(reads).toBe(2));
    expect(within(rowOf("Ledger")).getByRole("button", { name: /speaks for/i })).toHaveTextContent(
      "Billing",
    );
    expect(seen.filter((s) => s.method === "PATCH")).toHaveLength(1);
  });
});

describe("removing a bot already gone", () => {
  it("shows the brain's answer and reads the list again", async () => {
    let reads = 0;
    brain({
      ...team(["channel:write"]),
      ...routes(slack, [scout, ledger]),
      "GET /teams/{id}/channels/{channelID}/bots": () => {
        reads++;
        return { body: { items: reads === 1 ? [scout, ledger] : [scout] } };
      },
      "DELETE /teams/{id}/channels/{channelID}/bots/{botID}": { status: 404, text: "no such bot" },
    });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    await userEvent.click(screen.getByRole("button", { name: "Ledger's actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: /remove/i }));
    const dialog = await screen.findByRole("alertdialog", { name: "Remove Ledger?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Remove Ledger" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("no such bot");
    await waitFor(() => expect(reads).toBe(2));
  });

  it("ties the first bot's turned-off Remove to why", async () => {
    brain({ ...team(["channel:write"]), ...routes(slack, [scout, ledger]) });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    await userEvent.click(screen.getByRole("button", { name: "Scout's actions" }));
    expect(await screen.findByRole("menuitem", { name: /remove/i })).toHaveAccessibleDescription(
      /goes only with the channel/,
    );
  });
});

describe("the bot sheet", () => {
  it("asks once before a dismissal drops a typed token, then forgets it", async () => {
    stubScroll();
    const tg = { ...slack, provider: "telegram", name: "Support TG" };
    brain({
      ...team(["channel:write"]),
      ...routes(tg, [bot("s1", "Scout", "a1", { provider: "telegram", first: true })]),
    });
    at();
    await userEvent.click(await screen.findByRole("button", { name: /add a bot/i }));
    const sheet = await screen.findByRole("dialog", { name: "Add a bot to Support TG" });
    await userEvent.type(within(sheet).getByLabelText(/^bot token$/i), "1:HALF");
    await userEvent.keyboard("{Escape}");
    expect(await within(sheet).findByRole("alert")).toHaveTextContent(/forgotten once this closes/);
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    await userEvent.click(screen.getByRole("button", { name: /add a bot/i }));
    const again = await screen.findByRole("dialog", { name: "Add a bot to Support TG" });
    expect(within(again).getByLabelText(/^bot token$/i)).toHaveValue("");
  });

  it("gives a Slack bot's paths when the brain has no public address", async () => {
    brain({ ...team(["channel:write"]), ...routes(slack, [scout, ledger]) });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    await userEvent.click(screen.getByRole("button", { name: "Ledger's actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: /^edit$/i }));
    const sheet = await screen.findByRole("dialog", { name: "Edit Ledger" });
    expect(within(sheet).getByText(/no public address/i)).toBeInTheDocument();
    expect(sheet).toHaveTextContent("/hooks/slack/b2");
    expect(sheet).toHaveTextContent("/hooks/slack/b2/interactivity");
  });

  it("sends nothing until the channel's bots are read: its checks need them", async () => {
    stubScroll();
    const seen = brain({
      ...team(["channel:write"]),
      ...routes(slack, []),
      "GET /teams/{id}/channels/{channelID}/bots": () => new Promise(() => {}),
    });
    at();
    await userEvent.click(await screen.findByRole("button", { name: /add a bot/i }));
    const sheet = await screen.findByRole("dialog", { name: "Add a bot to Acme Slack" });
    expect(within(sheet).getByRole("button", { name: "Check and add" })).toBeDisabled();
    expect(seen.some((s) => s.method === "POST")).toBe(false);
  });

  it("starts afresh on each bot it opens on", async () => {
    stubScroll();
    brain({ ...team(["channel:write"]), ...routes(slack, [scout, ledger]) });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    await userEvent.click(screen.getByRole("button", { name: "Ledger's actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: /^edit$/i }));
    const first = await screen.findByRole("dialog", { name: "Edit Ledger" });
    await userEvent.type(within(first).getByLabelText(/^bot name$/i), "x");
    await userEvent.click(within(first).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    await userEvent.click(screen.getByRole("button", { name: "Scout's actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: /^edit$/i }));
    const second = await screen.findByRole("dialog", { name: "Edit Scout" });
    expect(within(second).getByLabelText(/^bot name$/i)).toHaveValue("Scout");
  });
});

describe("a channel's bots, to a reader", () => {
  it("offers nothing to add or change, and says what it takes", async () => {
    brain({ ...team([]), ...routes(slack, [scout, ledger]) });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    expect(screen.queryByRole("button", { name: /add a bot/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /'s actions$/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /speaks for/i })).toBeNull();
    // The agent is shown as text: the bot's name, then the agent it speaks for.
    expect(within(rowOf("Ledger")).getAllByText("Ledger")).toHaveLength(2);
    expect(screen.getByText("channel:write")).toBeInTheDocument();
  });
});

describe("while the bots are read", () => {
  it("says so, by name, in place of the list", async () => {
    brain({
      ...team([]),
      ...routes(slack, []),
      "GET /teams/{id}/channels/{channelID}/bots": () => new Promise(() => {}),
    });
    at();
    expect(await screen.findByRole("status", { name: "Loading bots" })).toBeInTheDocument();
  });

  it("names the tab with its count apart", async () => {
    brain({ ...team([]), ...routes(slack, [scout, ledger]) });
    at();
    expect(await screen.findByRole("tab", { name: "Bots 2" })).toBeInTheDocument();
  });
});

describe("a read again that fails", () => {
  // The list and the channel are read again once a bot is added. If that
  // read fails, what was read stays, and the sheet with its secret with it;
  // the page says the refresh failed.
  it("keeps the page, and an open sheet with the secret it shows once", async () => {
    stubScroll();
    const tg = { ...slack, provider: "telegram", name: "Support TG" };
    const first = bot("s1", "Scout", "a1", { provider: "telegram", first: true });
    let added = false;
    let failed = 0;
    const down = () => {
      failed++;
      return { status: 500, text: "the database went away" };
    };
    brain({
      ...team(["channel:write"]),
      ...AGENTS,
      "GET /teams/{id}/channels": () => (added ? down() : { body: { items: [tg] } }),
      "GET /teams/{id}/channels/{channelID}/bots": () =>
        added ? down() : { body: { items: [first] } },
      "POST /teams/{id}/channels/{channelID}/bots": () => {
        added = true;
        return {
          status: 201,
          body: {
            ...bot("b3", "Billing", "a3", { provider: "telegram" }),
            connected: false,
            signing_secret: "oawh_ONCE",
          },
        };
      },
    });
    at();
    await userEvent.click(await screen.findByRole("button", { name: /add a bot/i }));
    const sheet = await screen.findByRole("dialog", { name: "Add a bot to Support TG" });
    await userEvent.click(within(sheet).getByRole("button", { name: /speaks for/i }));
    await userEvent.click(await screen.findByRole("option", { name: /Billing/ }));
    await userEvent.type(within(sheet).getByLabelText(/^bot token$/i), "1:TEST");
    await userEvent.click(within(sheet).getByRole("button", { name: "Check and add" }));

    const result = await screen.findByRole("dialog", { name: "One step left in Telegram" });
    await waitFor(() => expect(failed).toBe(2));
    expect(result).toBeInTheDocument();
    expect(result.textContent).toContain("secret_token=oawh_ONCE");
    // Behind the open sheet, the page is still there, and says the refresh failed.
    expect(screen.getByRole("heading", { name: "Support TG", hidden: true })).toBeInTheDocument();
    await waitFor(() =>
      expect(failedLines(true)).toEqual(
        expect.arrayContaining([
          expect.stringContaining("Couldn't refresh the team's channels"),
          expect.stringContaining("Couldn't refresh the bots of Support TG"),
        ]),
      ),
    );
  });
});

describe("the bot sheet, when the bots can't be read", () => {
  it("says why nothing can be saved, and reads them again when asked", async () => {
    stubScroll();
    let down = true;
    brain({
      ...team(["channel:write"]),
      ...routes(slack, []),
      "GET /teams/{id}/channels/{channelID}/bots": () =>
        down ? { status: 500, text: "the brain is down" } : { body: { items: [scout, ledger] } },
    });
    at();
    await userEvent.click(await screen.findByRole("button", { name: /add a bot/i }));
    const sheet = await screen.findByRole("dialog", { name: "Add a bot to Acme Slack" });
    const why = await within(sheet).findByRole("alert");
    expect(why).toHaveTextContent(
      "Couldn't load the bots of Acme Slack, so nothing can be checked or saved yet.",
    );
    expect(why).toHaveTextContent("the brain is down");
    expect(within(sheet).getByRole("button", { name: "Check and add" })).toBeDisabled();

    down = false;
    await userEvent.click(within(why).getByRole("button", { name: /try again/i }));
    await waitFor(() =>
      expect(within(sheet).getByRole("button", { name: "Check and add" })).toBeEnabled(),
    );
    expect(within(sheet).queryByRole("alert")).toBeNull();
  });
});

describe("the remove dialog", () => {
  it("opens again clean after a refusal it was closed on", async () => {
    brain({
      ...team(["channel:write"]),
      ...routes(slack, [scout, ledger]),
      "DELETE /teams/{id}/channels/{channelID}/bots/{botID}": {
        status: 502,
        text: "Slack could not be reached",
      },
    });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    const remove = async () => {
      await userEvent.click(screen.getByRole("button", { name: "Ledger's actions" }));
      await userEvent.click(await screen.findByRole("menuitem", { name: /remove/i }));
      return screen.findByRole("alertdialog", { name: "Remove Ledger?" });
    };
    const dialog = await remove();
    await userEvent.click(within(dialog).getByRole("button", { name: "Remove Ledger" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("could not be reached");
    await userEvent.click(within(dialog).getByRole("button", { name: "Keep it" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());

    const again = await remove();
    expect(within(again).queryByRole("alert")).toBeNull();
  });
});

describe("the bots, to a screen reader", () => {
  it("has nothing axe finds wrong: the list, the sheet, and the remove dialog", async () => {
    stubScroll();
    brain({ ...team(["channel:write"]), ...routes(slack, [scout, ledger]) });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    expect(await axeProblems()).toEqual([]);

    await userEvent.click(screen.getByRole("button", { name: /add a bot/i }));
    await screen.findByRole("dialog", { name: "Add a bot to Acme Slack" });
    expect(await axeProblems()).toEqual([]);
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    await userEvent.click(screen.getByRole("button", { name: "Ledger's actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: /remove/i }));
    await screen.findByRole("alertdialog", { name: "Remove Ledger?" });
    expect(await axeProblems()).toEqual([]);
  });
});

describe("an edit open while the bots are read again", () => {
  it("keeps the sheet, and the token typed in it, when the read fails", async () => {
    let down = false;
    brain({
      ...team(["channel:write"]),
      ...routes(slack, [scout, ledger]),
      "GET /teams/{id}/channels": () =>
        down ? { status: 500, text: "the database went away" } : { body: { items: [slack] } },
      "GET /teams/{id}/channels/{channelID}/bots": () =>
        down
          ? { status: 500, text: "the database went away" }
          : { body: { items: [scout, ledger] } },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    showAt("/ui/channels/s1", [["/ui/channels/$channelId", Route]], false, client);
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    await userEvent.click(screen.getByRole("button", { name: "Ledger's actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: /replace its token/i }));
    const sheet = await screen.findByRole("dialog", { name: "Edit Ledger" });
    await userEvent.type(within(sheet).getByLabelText(/^new bot token$/i), "xoxb-HALF");

    down = true;
    await act(() => client.refetchQueries());
    await waitFor(() => expect(failedLines(true)).not.toEqual([]));
    expect(screen.getByRole("dialog", { name: "Edit Ledger" })).toBe(sheet);
    expect(within(sheet).getByLabelText(/^new bot token$/i)).toHaveValue("xoxb-HALF");
    expect(within(sheet).getByRole("button", { name: "Save" })).toBeEnabled();
  });
});

describe("the bot sheet's every view, to a screen reader", () => {
  it("has nothing axe finds wrong editing a bot, or on the step a Slack bot leaves", async () => {
    stubScroll();
    brain({
      ...team(["channel:write"]),
      ...routes(slack, [scout, ledger]),
      "POST /teams/{id}/channels/{channelID}/bots": {
        status: 201,
        body: { ...bot("b3", "Billing", "a3"), hook_url: "https://h.example/b3", connected: false },
      },
    });
    at();
    await screen.findByRole("table", { name: "Bots of Acme Slack" });
    await userEvent.click(screen.getByRole("button", { name: "Ledger's actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: /replace its token/i }));
    await screen.findByRole("dialog", { name: "Edit Ledger" });
    expect(await axeProblems()).toEqual([]);
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    await userEvent.click(screen.getByRole("button", { name: /add a bot/i }));
    const sheet = await screen.findByRole("dialog", { name: "Add a bot to Acme Slack" });
    await userEvent.click(within(sheet).getByRole("button", { name: /speaks for/i }));
    await userEvent.click(await screen.findByRole("option", { name: /Billing/ }));
    await userEvent.type(within(sheet).getByLabelText(/^bot token$/i), "xoxb-T");
    await userEvent.type(within(sheet).getByLabelText(/^signing secret$/i), "S");
    await userEvent.click(within(sheet).getByRole("button", { name: "Check and add" }));
    await screen.findByRole("dialog", { name: "One step left in Slack" });
    expect(await axeProblems()).toEqual([]);
  });
});

describe("a channel's bots, off the Bots tab", () => {
  // The sheet reads them only once it opens: another tab needs none.
  it("are not read until the sheet opens", async () => {
    stubScroll();
    const seen = brain({
      ...team(["channel:write"]),
      ...routes(slack, [scout, ledger]),
      "GET /teams/{id}/sessions": { body: { items: [] } },
    });
    showAt("/ui/channels/s1?tab=chats", [["/ui/channels/$channelId", Route]]);
    await screen.findByText("No chats yet");
    const reads = () => seen.filter((x) => x.path.endsWith("/bots")).length;
    expect(reads()).toBe(0);
    await userEvent.click(screen.getByRole("button", { name: /add a bot/i }));
    await screen.findByRole("dialog", { name: "Add a bot to Acme Slack" });
    await waitFor(() => expect(reads()).toBe(1));
  });
});

describe("adding a bot, while the brain answers", () => {
  it("stays open, says it waits, and holds Cancel, then shows the secret", async () => {
    stubScroll();
    let answer: (r: object) => void = () => {};
    const tg = { ...slack, provider: "telegram", name: "Support TG" };
    brain({
      ...team(["channel:write"]),
      ...routes(tg, [bot("s1", "Scout", "a1", { provider: "telegram", first: true })]),
      "POST /teams/{id}/channels/{channelID}/bots": () =>
        new Promise((resolve) => {
          answer = resolve;
        }),
    });
    at();
    await userEvent.click(await screen.findByRole("button", { name: /add a bot/i }));
    const sheet = await screen.findByRole("dialog", { name: "Add a bot to Support TG" });
    await userEvent.click(within(sheet).getByRole("button", { name: /speaks for/i }));
    await userEvent.click(await screen.findByRole("option", { name: /Billing/ }));
    await userEvent.type(within(sheet).getByLabelText(/^bot token$/i), "1:TEST");
    await userEvent.click(within(sheet).getByRole("button", { name: "Check and add" }));

    expect(await within(sheet).findByText(/Waiting for the brain's answer/)).toBeInTheDocument();
    expect(within(sheet).getByRole("button", { name: "Cancel" })).toBeDisabled();
    await userEvent.keyboard("{Escape}");
    await userEvent.click(within(sheet).getByRole("button", { name: "Close" }));
    expect(screen.getByRole("dialog", { name: "Add a bot to Support TG" })).toBe(sheet);

    answer({
      status: 201,
      body: {
        ...bot("b3", "Billing", "a3", { provider: "telegram" }),
        connected: false,
        signing_secret: "oawh_ONCE",
      },
    });
    const result = await screen.findByRole("dialog", { name: "One step left in Telegram" });
    expect(result.textContent).toContain("secret_token=oawh_ONCE");
  });
});

describe("no bots, read again", () => {
  it("says the refresh failed above the empty state", async () => {
    let down = false;
    brain({
      ...team(["channel:write"]),
      ...routes(slack, []),
      "GET /teams/{id}/channels/{channelID}/bots": () =>
        down ? { status: 500, text: "the database went away" } : { body: { items: [] } },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    showAt("/ui/channels/s1", [["/ui/channels/$channelId", Route]], false, client);
    expect(await screen.findByText("No bots yet")).toBeInTheDocument();
    down = true;
    await act(() => client.refetchQueries({ queryKey: ["bots"] }));
    await waitFor(() => expect(failedLines()).not.toEqual([]));
    expect(screen.getByText("No bots yet")).toBeInTheDocument();
    expect(failedLines()).toEqual([
      expect.stringContaining("Couldn't refresh the bots of Acme Slack"),
    ]);
  });
});

describe("the bot sheet, while a request is out", () => {
  const tg = { ...slack, provider: "telegram", name: "Support TG" };
  const first = bot("s1", "Scout", "a1", { provider: "telegram", first: true });
  const hung = () => new Promise<never>(() => {});

  async function adding() {
    await userEvent.click(await screen.findByRole("button", { name: /add a bot/i }));
    const sheet = await screen.findByRole("dialog", { name: "Add a bot to Support TG" });
    await userEvent.click(within(sheet).getByRole("button", { name: /speaks for/i }));
    await userEvent.click(await screen.findByRole("option", { name: /Billing/ }));
    await userEvent.type(within(sheet).getByLabelText(/^bot token$/i), "1:TEST");
    return sheet;
  }

  // A click outside is a dismissal like Escape: it waits for the answer too.
  it("stays open on a click outside it", async () => {
    stubScroll();
    brain({
      ...team(["channel:write"]),
      ...routes(tg, [first]),
      "POST /teams/{id}/channels/{channelID}/bots": hung,
    });
    at();
    const sheet = await adding();
    await userEvent.click(within(sheet).getByRole("button", { name: "Check and add" }));
    await within(sheet).findByText(/Waiting for the brain's answer/);
    // Twice: a typed token alone would hold the first, asking first.
    for (let i = 0; i < 2; i++) {
      await userEvent.pointer({
        keys: "[MouseLeft]",
        target: document.querySelector("[data-slot=sheet-overlay]") as HTMLElement,
      });
    }
    expect(screen.getByRole("dialog", { name: "Add a bot to Support TG" })).toBe(sheet);
    expect(within(sheet).queryByText(/forgotten once this closes/)).toBeNull();
  });

  // Two presses before the sheet has drawn its wait send one request, not two.
  it("sends once for two presses together", async () => {
    stubScroll();
    const seen = brain({
      ...team(["channel:write"]),
      ...routes(tg, [first]),
      "POST /teams/{id}/channels/{channelID}/bots": hung,
    });
    at();
    const sheet = await adding();
    const form = within(sheet)
      .getByRole("button", { name: "Check and add" })
      .closest("form") as HTMLFormElement;
    act(() => {
      fireEvent.submit(form);
      fireEvent.submit(form);
    });
    await within(sheet).findByText(/Waiting for the brain's answer/);
    expect(seen.filter((x) => x.method === "POST")).toHaveLength(1);
  });

  // A new token in flight holds the edit as adding does: its answer may be a command to run.
  it("holds an edit with a new token until the brain answers", async () => {
    stubScroll();
    const old = bot("b2", "Ledger", "a2", { provider: "telegram" });
    brain({
      ...team(["channel:write"]),
      ...routes(tg, [first, old]),
      "PATCH /teams/{id}/channels/{channelID}/bots/{botID}": hung,
    });
    at();
    await screen.findByRole("table", { name: "Bots of Support TG" });
    await userEvent.click(screen.getByRole("button", { name: "Ledger's actions" }));
    await userEvent.click(await screen.findByRole("menuitem", { name: /replace its token/i }));
    const sheet = await screen.findByRole("dialog", { name: "Edit Ledger" });
    await userEvent.type(within(sheet).getByLabelText(/^new bot token$/i), "2:NEW");
    await userEvent.click(within(sheet).getByRole("button", { name: "Save" }));

    expect(await within(sheet).findByText(/Waiting for the brain's answer/)).toBeInTheDocument();
    expect(within(sheet).getByRole("button", { name: "Cancel" })).toBeDisabled();
    await userEvent.keyboard("{Escape}");
    await userEvent.click(within(sheet).getByRole("button", { name: "Close" }));
    await userEvent.pointer({
      keys: "[MouseLeft]",
      target: document.querySelector("[data-slot=sheet-overlay]") as HTMLElement,
    });
    expect(screen.getByRole("dialog", { name: "Edit Ledger" })).toBe(sheet);
  });

  it("has nothing axe finds wrong in the warning a dismissal gives", async () => {
    stubScroll();
    brain({ ...team(["channel:write"]), ...routes(tg, [first]) });
    at();
    const sheet = await adding();
    await userEvent.keyboard("{Escape}");
    await within(sheet).findByText(/forgotten once this closes/);
    expect(await axeProblems()).toEqual([]);
  });
});
