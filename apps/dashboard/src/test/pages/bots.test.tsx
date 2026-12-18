import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, onTestFinished, vi } from "vitest";

import { setToken } from "@/api/token";
import { brain, pageOf, STAMP, showAt, TEAM, team } from "@/test/brain";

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

/** The pickers scroll their active option into view, which jsdom lacks. */
function stubScroll() {
  Element.prototype.scrollIntoView = vi.fn();
  onTestFinished(() => {
    delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
  });
}

function rowOf(name: string): HTMLElement {
  const table = screen.getByRole("table", { name: /^bots of/i });
  const cell = within(table).getByText(name, { selector: "span.font-medium" });
  return cell.closest("tr") as HTMLElement;
}

function sent(seen: { method: string; body: BodyInit | null | undefined }[], method: string) {
  const s = seen.find((x) => x.method === method);
  return s ? JSON.parse(String(s.body)) : undefined;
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
    expect(seen.filter((s) => s.path.endsWith("/bots") && s.method === "GET").length).toBe(2);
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
