import { QueryClient } from "@tanstack/react-query";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, onTestFinished, vi } from "vitest";

import { MAX_PAGES } from "@/api/channels";
import { setToken } from "@/api/token";
import { brain, pageOf, STAMP, showAt, TEAM, team } from "@/test/brain";
import { axeProblems, failedLines, sent, stubScroll } from "@/test/helpers";

const { Route } = await import("@/routes/ui.channels.index");
const { Route: ChannelRoute } = await import("@/routes/ui.channels.$channelId");
await pageOf(Route);
await pageOf(ChannelRoute);

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
  setToken(null);
});

const at = (path = "/ui/channels/") =>
  showAt(path, [
    ["/ui/channels/", Route],
    ["/ui/channels/$channelId", ChannelRoute],
  ]);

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
const acme = {
  ...support,
  id: "s1",
  provider: "slack",
  name: "Acme Slack",
  bot_count: 4,
  bot_agents: ["Scout", "Ledger", "Helper"],
};
const GENERATED = "oawh_generated-in-the-brain";
const PASTED = " pasted secret ";
const HOOK_URL = "https://hooks.example.com/hooks/custom/c1";

/** The team's agents, for the connect form's choice of who answers. */
const AGENTS = {
  "GET /teams/{id}/agents": { body: { items: [{ id: "a1", name: "triage" }] } },
};

const listed = (...items: object[]) => ({
  "GET /teams/{id}/channels": { body: { items } },
});

/** The row a channel's name sits in. */
function rowOf(name: string): HTMLElement {
  return screen.getByRole("link", { name }).closest("tr") as HTMLElement;
}

/** Opens Connect, picks the platform and the name, and goes to the second step. */
async function connect(platform: RegExp, name: string) {
  stubScroll();
  await userEvent.click(await screen.findByRole("button", { name: /connect a channel/i }));
  await userEvent.click(screen.getByRole("radio", { name: platform }));
  await userEvent.type(screen.getByLabelText(/^name$/i), name);
  await userEvent.click(screen.getByRole("button", { name: /^next$/i }));
}

/** Chooses the agent that answers, or that the first bot speaks for. */
async function pickAgent() {
  await userEvent.click(
    await screen.findByRole("button", { name: /^(answered by|first bot speaks for)/i }),
  );
  await userEvent.click(await screen.findByRole("option", { name: "triage" }));
}

describe("the list", () => {
  it("shows each channel's platform, its bots' agents, who waits and when it last carried a message", async () => {
    brain({
      ...team(["channel:read"]),
      ...listed(acme, support),
      "GET /teams/{id}/senders/pending": {
        body: {
          items: [
            {
              sender_ref: "U1",
              sender_name: "p",
              seen_count: 1,
              first_seen: STAMP,
              last_seen: STAMP,
              channel_id: "s1",
              channel_name: "Acme Slack",
              channel_provider: "slack",
            },
            {
              sender_ref: "U2",
              sender_name: "q",
              seen_count: 1,
              first_seen: STAMP,
              last_seen: STAMP,
              channel_id: "s1",
              channel_name: "Acme Slack",
              channel_provider: "slack",
            },
          ],
        },
      },
    });
    at();

    const row = rowOf(await screen.findByText("Acme Slack").then((e) => e.textContent ?? ""));
    expect(within(row).getByText("Slack")).toBeInTheDocument();
    for (const a of ["Scout", "Ledger", "Helper"]) {
      expect(within(row).getByText(a)).toBeInTheDocument();
    }
    expect(within(row).getByText("+1")).toBeInTheDocument();
    expect(
      await within(row).findByRole("link", { name: "2 people waiting on Acme Slack" }),
    ).toHaveAttribute("href", "/ui/channels/s1?tab=people");
    const custom = rowOf("support");
    expect(within(custom).getByText(/one agent answers; no bots/i)).toBeInTheDocument();
    expect(within(custom).getByText("0")).toBeInTheDocument();
  });

  // Who waits is a stranger's name: without channel:read it is not even asked for.
  it("asks nothing of the queue without channel:read", async () => {
    const seen = brain({ ...team([]), ...listed(acme) });
    at();
    await screen.findByText("Acme Slack");
    expect(seen.some((s) => s.path.includes("/senders/pending"))).toBe(false);
    expect(within(rowOf("Acme Slack")).getByText("—")).toBeInTheDocument();
  });

  it("shows the brain's error with a way to try again", async () => {
    brain({
      ...team([]),
      "GET /teams/{id}/channels": { status: 500, text: "the database is down" },
    });
    at();
    expect(await screen.findByText(/the database is down/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /try again/i })).toBeInTheDocument();
  });

  it("points an empty team at Connect, not at a command", async () => {
    brain({ ...team(["channel:write"]), ...AGENTS, ...listed() });
    at();
    expect(await screen.findByText("No channels yet")).toBeInTheDocument();
    expect(screen.queryByText(/oa channels/)).toBeNull();
  });

  it("offers no write action without channel:write, and says what it takes", async () => {
    brain({ ...team([]), ...listed(support) });
    at();
    await screen.findByText("support");
    expect(await screen.findByText("channel:write")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /connect a channel/i })).toBeNull();
  });

  it("opens a channel's page from its row, by the keyboard too", async () => {
    brain({ ...team([]), ...listed(support) });
    const router = at();
    await screen.findByText("support");
    rowOf("support").focus();
    await userEvent.keyboard("{Enter}");
    expect(await screen.findByRole("heading", { name: "support" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/ui/channels/c1");
  });

  // The filter lives in the address, so a filtered list can be linked.
  it("filters by platform, in the address", async () => {
    brain({ ...team([]), ...listed(acme, support) });
    const router = at();
    await userEvent.click(await screen.findByRole("button", { name: "Slack 1" }));
    expect(screen.queryByText("support")).toBeNull();
    expect(screen.getByText("Acme Slack")).toBeInTheDocument();
    expect(router.state.location.search).toEqual({ platform: "slack" });
    await userEvent.click(screen.getByRole("button", { name: "All 2" }));
    expect(await screen.findByText("support")).toBeInTheDocument();
  });

  it("ignores a platform it does not know in the address", async () => {
    brain({ ...team([]), ...listed(acme, support) });
    at("/ui/channels/?platform=discord");
    expect(await screen.findByText("support")).toBeInTheDocument();
    expect(screen.getByText("Acme Slack")).toBeInTheDocument();
  });
});

describe("a quiet channel", () => {
  const silent = { ...support, id: "c2", name: "silent", sessions_24h: 0 };

  it("is counted, and marked, for someone who reads every conversation", async () => {
    brain({ ...team(["session:read_all"]), ...listed(support, silent) });
    at();
    expect(
      await screen.findByText("1 channel had no message in the last day."),
    ).toBeInTheDocument();
    expect(within(rowOf("silent")).getByText("Quiet for a day")).toBeInTheDocument();
    expect(within(rowOf("support")).getByText("Receiving")).toBeInTheDocument();
  });

  // The list counts only the sessions this person may open: their own
  // quiet is not the channel's.
  it("is not counted, nor marked, for someone who sees only their own conversations", async () => {
    brain({ ...team([]), ...listed(support, silent) });
    at();
    await screen.findByText("silent");
    expect(screen.queryByText(/no message in the last day/)).toBeNull();
    expect(screen.queryByText("Quiet for a day")).toBeNull();
  });

  // Every page is read, so the count is the whole team's.
  it("is counted across every page of the list", async () => {
    brain({
      ...team(["session:read_all"]),
      "GET /teams/{id}/channels": (s) =>
        s.path.includes("cursor=more")
          ? { body: { items: [silent] } }
          : { body: { items: [support], next_cursor: "more" } },
    });
    at();
    expect(
      await screen.findByText("1 channel had no message in the last day."),
    ).toBeInTheDocument();
  });
});

describe("connecting a channel", () => {
  it("asks for the platform and a name before anything else", async () => {
    brain({ ...team(["channel:write"]), ...AGENTS, ...listed() });
    at();
    await userEvent.click(await screen.findByRole("button", { name: /connect a channel/i }));
    expect(screen.getByRole("radio", { name: /slack/i })).toBeChecked();
    expect(screen.getByRole("radio", { name: /custom webhook/i })).toBeInTheDocument();
    // The dashboard is every team's already.
    expect(screen.queryByRole("radio", { name: /dashboard/i })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: /^next$/i }));
    expect(screen.getByRole("alert")).toHaveTextContent("A channel needs a name.");
    expect(screen.queryByText(/step 2 of 2/i)).toBeNull();
  });

  it("keeps the name on the way back", async () => {
    brain({ ...team(["channel:write"]), ...AGENTS, ...listed() });
    at();
    await connect(/custom webhook/i, "support");
    await userEvent.click(screen.getByRole("button", { name: /^back$/i }));
    expect(screen.getByLabelText(/^name$/i)).toHaveValue("support");
  });

  it("shows a generated secret once, asks before closing on it, and opens the channel after", async () => {
    const seen = brain({
      ...team(["channel:write"]),
      ...AGENTS,
      "GET /teams/{id}/channels": () => ({
        body: { items: sent(seen, "POST") ? [support] : [] },
      }),
      "POST /teams/{id}/channels": { status: 201, body: { ...support, signing_secret: GENERATED } },
    });
    const router = at();

    await connect(/custom webhook/i, "support");
    await pickAgent();
    await userEvent.click(screen.getByRole("button", { name: /^connect$/i }));

    expect(await screen.findByText(GENERATED)).toBeInTheDocument();
    expect(screen.getByText("POST /hooks/custom/c1")).toBeInTheDocument();
    expect(sent(seen, "POST")).toEqual({ name: "support", provider: "custom", agent_id: "a1" });

    // Escape closes nothing the first time: the secret would be gone.
    await userEvent.keyboard("{Escape}");
    expect(await screen.findByText(/can't be shown again once this closes/i)).toBeInTheDocument();
    expect(screen.getByText(GENERATED)).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: /i have stored it/i }));
    await waitFor(() => expect(screen.queryByText(GENERATED)).toBeNull());
    expect(router.state.location.pathname).toBe("/ui/channels/c1");
  });

  it("sends a pasted secret as typed, and never shows it back", async () => {
    const seen = brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(),
      "POST /teams/{id}/channels": { status: 201, body: support },
    });
    at();
    await connect(/custom webhook/i, "support");
    await pickAgent();
    await userEvent.click(screen.getByLabelText(/gave me a signing secret/i));
    const field = screen.getByLabelText(/^signing secret$/i);
    expect(field).toHaveAttribute("type", "password");
    expect(field).toHaveAttribute("autocomplete", "new-password");
    await userEvent.type(field, PASTED);
    await userEvent.click(screen.getByRole("button", { name: /^connect$/i }));

    expect(await screen.findByText(/in the secret store/i)).toBeInTheDocument();
    expect(sent(seen, "POST")).toEqual({
      name: "support",
      provider: "custom",
      agent_id: "a1",
      signing_secret: PASTED,
    });
    expect(screen.queryByText(PASTED.trim())).toBeNull();
  });

  it("keeps the form open with the brain's reason when it refuses", async () => {
    brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(support),
      "POST /teams/{id}/channels": { status: 409, text: "a channel with that name already exists" },
    });
    at();
    await connect(/custom webhook/i, "support");
    await pickAgent();
    await userEvent.click(screen.getByRole("button", { name: /^connect$/i }));
    expect(await screen.findByRole("alert")).toHaveTextContent("already exists");
    expect(screen.getByRole("button", { name: /^connect$/i })).toBeInTheDocument();
  });

  it("asks once before a dismissal drops a typed secret, then forgets it", async () => {
    brain({ ...team(["channel:write"]), ...AGENTS, ...listed() });
    at();
    await connect(/custom webhook/i, "support");
    await userEvent.click(screen.getByLabelText(/gave me a signing secret/i));
    await userEvent.type(screen.getByLabelText(/^signing secret$/i), "half typed");
    await userEvent.keyboard("{Escape}");
    // The first Escape asks and keeps what was typed.
    expect(await screen.findByRole("alert")).toHaveTextContent(/forgotten once this closes/i);
    expect(screen.getByLabelText(/^signing secret$/i)).toHaveValue("half typed");
    await userEvent.keyboard("{Escape}");

    await userEvent.click(await screen.findByRole("button", { name: /connect a channel/i }));
    expect(screen.getByLabelText(/^name$/i)).toHaveValue("");
    await userEvent.click(screen.getByRole("radio", { name: /custom webhook/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "x");
    await userEvent.click(screen.getByRole("button", { name: /^next$/i }));
    expect(screen.queryByLabelText(/^signing secret$/i)).toBeNull();
    expect(screen.getByLabelText(/gave me a signing secret/i)).not.toBeChecked();
  });

  it("closes on Cancel without asking, as Cancel already means it", async () => {
    brain({ ...team(["channel:write"]), ...AGENTS, ...listed() });
    at();
    await connect(/telegram/i, "support");
    await userEvent.type(screen.getByLabelText(/^bot token$/i), "123:abc");
    await userEvent.click(screen.getByRole("button", { name: /^back$/i }));
    await userEvent.click(screen.getByRole("button", { name: /^cancel$/i }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("hands over the full URL when the brain knows its public address", async () => {
    brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(),
      "POST /teams/{id}/channels": {
        status: 201,
        body: { ...support, hook_url: HOOK_URL, signing_secret: GENERATED },
      },
    });
    at();
    await connect(/custom webhook/i, "support");
    await pickAgent();
    await userEvent.click(screen.getByRole("button", { name: /^connect$/i }));
    expect(await screen.findByText(`POST ${HOOK_URL}`)).toBeInTheDocument();
    expect(screen.getByText("Webhook URL")).toBeInTheDocument();
    expect(screen.queryByText(/setWebhook/)).toBeNull();
  });

  // Unknown is not "has agents": Connect waits, and the way to try again is offered.
  it("holds Connect when the team's agents can't be read", async () => {
    const seen = brain({
      ...team(["channel:write"]),
      "GET /teams/{id}/agents": { status: 500, body: "down" },
      ...listed(),
    });
    at();
    await connect(/custom webhook/i, "support");
    expect(await screen.findByText(/couldn't load the team's agents/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^connect$/i })).toBeDisabled();
    expect(seen.some((s) => s.method === "POST")).toBe(false);
  });

  it("points a team with no agent at making one", async () => {
    brain({
      ...team(["channel:write"]),
      "GET /teams/{id}/agents": { body: { items: [] } },
      ...listed(),
    });
    at();
    await connect(/slack/i, "Acme Slack");
    expect(await screen.findByText(/has no agent yet/i)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /create an agent/i })).toHaveAttribute(
      "href",
      "/ui/agents/new",
    );
    expect(screen.getByRole("button", { name: /^connect$/i })).toBeDisabled();
  });
});

describe("connecting slack", () => {
  const TOKEN = "xoxb-TEST-ONLY-NOT-A-TOKEN";
  const SECRET = "TEST-ONLY-signing-secret";
  const SL_HOOK = "https://hooks.example.com/hooks/slack/s1";
  const slack = { ...acme, can_reply: true, bot_count: 1, bot_agents: ["triage"] };

  async function filled() {
    await connect(/slack/i, "Acme Slack");
    await pickAgent();
    await userEvent.type(screen.getByLabelText(/^bot token$/i), TOKEN);
    await userEvent.type(screen.getByLabelText(/^signing secret$/i), SECRET);
    await userEvent.click(screen.getByRole("button", { name: /^connect$/i }));
  }

  it("walks through making the app named after the agent, and asks for both values as passwords", async () => {
    brain({ ...team(["channel:write"]), ...AGENTS, ...listed() });
    at();
    await connect(/slack/i, "Acme Slack");
    await pickAgent();
    const steps = screen.getByRole("list", { name: /making its slack app/i });
    expect(within(steps).getAllByRole("listitem")).toHaveLength(3);
    const create = within(steps).getByRole("link", { name: /create the slack app/i });
    expect(create).toHaveAttribute("target", "_blank");
    expect(create).toHaveAttribute("rel", expect.stringContaining("noopener"));
    const manifest = JSON.parse(
      new URL(create.getAttribute("href") ?? "").searchParams.get("manifest_json") ?? "{}",
    );
    expect(manifest.display_information.name).toBe("triage");
    expect(screen.getByLabelText(/^bot token$/i)).toHaveAttribute("type", "password");
    expect(screen.getByLabelText(/^signing secret$/i)).toHaveAttribute("type", "password");
    expect(screen.queryByLabelText(/gave me a signing secret/i)).toBeNull();
  });

  it("sends both, then gives the Request URL to paste, and never shows either back", async () => {
    const seen = brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(),
      "POST /teams/{id}/channels": { status: 201, body: { ...slack, hook_url: SL_HOOK } },
    });
    at();
    await filled();

    const sheet = await screen.findByRole("dialog", { name: /one step left in slack/i });
    expect(sent(seen, "POST")).toEqual({
      name: "Acme Slack",
      provider: "slack",
      agent_id: "a1",
      signing_secret: SECRET,
      credentials: { bot_token: TOKEN },
    });
    const text = sheet.textContent ?? "";
    expect(text).toMatch(/event subscriptions/i);
    expect(
      within(sheet).getByRole("button", { name: `Copy the Request URL ${SL_HOOK}` }),
    ).toBeInTheDocument();
    expect(
      within(sheet).getByRole("button", {
        name: `Copy the Interactivity Request URL ${SL_HOOK}/interactivity`,
      }),
    ).toBeInTheDocument();
    expect(text).not.toContain(TOKEN);
    expect(text).not.toContain(SECRET);
  });

  it("says Slack cannot reach a brain with no public address", async () => {
    brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(),
      "POST /teams/{id}/channels": { status: 201, body: slack },
    });
    at();
    await filled();
    const sheet = await screen.findByRole("dialog", { name: /one step left in slack/i });
    // Said once for both addresses, not under each step.
    expect(sheet.textContent?.match(/no public address/gi)).toHaveLength(1);
    expect(within(sheet).queryByRole("button", { name: /^copy the/i })).toBeNull();
    expect(sheet.textContent).toMatch(/reaches the events path above/i);
    expect(sheet.textContent).toContain("/hooks/slack/s1/interactivity");
  });

  it("keeps the form open with the brain's reason when Slack refuses the token", async () => {
    brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(),
      "POST /teams/{id}/channels": { status: 400, body: "the bot token is not one Slack knows" },
    });
    at();
    await filled();
    expect(await screen.findByRole("alert")).toHaveTextContent("not one Slack knows");
    expect(screen.getByLabelText(/^bot token$/i)).toHaveValue(TOKEN);
  });
});

describe("connecting telegram", () => {
  const TOKEN = "123456:TEST-ONLY-NOT-A-TOKEN";
  const telegram = { ...support, id: "t1", provider: "telegram", name: "bot", can_reply: true };
  const TG_HOOK = "https://hooks.example.com/hooks/telegram/t1";

  async function filled() {
    await connect(/telegram/i, "bot");
    await pickAgent();
    await userEvent.type(screen.getByLabelText(/^bot token$/i), TOKEN);
    await userEvent.click(screen.getByRole("button", { name: /^connect$/i }));
  }

  it("asks for a bot token, as a password, and no signing secret", async () => {
    brain({ ...team(["channel:write"]), ...AGENTS, ...listed() });
    at();
    await connect(/telegram/i, "bot");
    expect(screen.getByLabelText(/^bot token$/i)).toHaveAttribute("type", "password");
    expect(screen.getByText(/from @BotFather/i)).toBeInTheDocument();
    expect(screen.queryByLabelText(/gave me a signing secret/i)).toBeNull();
  });

  it("sends the token, shows the setWebhook step with a placeholder, and never the token", async () => {
    const seen = brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(),
      "POST /teams/{id}/channels": {
        status: 201,
        body: { ...telegram, hook_url: TG_HOOK, signing_secret: GENERATED },
      },
    });
    at();
    await filled();
    const sheet = await screen.findByRole("dialog", { name: /one step left in telegram/i });
    expect(sent(seen, "POST")).toEqual({
      name: "bot",
      provider: "telegram",
      agent_id: "a1",
      credentials: { bot_token: TOKEN },
    });
    const text = sheet.textContent ?? "";
    expect(text).toContain("bot<bot token>/setWebhook");
    expect(text).toContain(`url=${TG_HOOK}`);
    expect(text).toContain(`secret_token=${GENERATED}`);
    expect(text).not.toContain(TOKEN);
  });

  // The brain pointed the bot itself: nothing to run, no secret to keep,
  // and the brain's warning about the bot is read.
  it("says the bot is connected, with the brain's warning and no step left", async () => {
    const WARNING = "This bot's privacy mode is on, so in a group it only sees commands to it.";
    brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(),
      "POST /teams/{id}/channels": {
        status: 201,
        body: {
          ...telegram,
          hook_url: TG_HOOK,
          signing_secret: GENERATED,
          connected: true,
          warnings: [WARNING],
        },
      },
    });
    at();
    await filled();
    const sheet = await screen.findByRole("dialog", { name: /connected bot/i });
    const text = sheet.textContent ?? "";
    expect(text).toMatch(/now sends its messages here/i);
    expect(within(sheet).getByRole("alert")).toHaveTextContent(WARNING);
    expect(text).not.toContain("setWebhook");
    expect(text).not.toContain(GENERATED);
    expect(within(sheet).getByRole("button", { name: "Done" })).toBeInTheDocument();
  });

  it("keeps the form open with the brain's reason when Telegram refuses the token", async () => {
    brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(),
      "POST /teams/{id}/channels": { status: 400, text: "Telegram refused the bot token" },
    });
    at();
    await filled();
    expect(await screen.findByRole("alert")).toHaveTextContent("Telegram refused the bot token");
  });
});

describe("connecting a WhatsApp number", () => {
  // A linked number names its agent as any channel does, and is linked next,
  // in the same sheet, from the phone.
  it("is sent with its agent, then offers to link the number, then opens the channel", async () => {
    const wa = { ...support, id: "w1", provider: "whatsapp", name: "numbers", can_pair: true };
    const seen = brain({
      ...team(["channel:write"]),
      ...AGENTS,
      "GET /teams/{id}/channels": () => ({ body: { items: sent(seen, "POST") ? [wa] : [] } }),
      "POST /teams/{id}/channels": { status: 201, body: wa },
      "GET /teams/{id}/channels/{channelID}/pairing": { body: { state: "unpaired", held: true } },
    });
    const router = at();
    await connect(/whatsapp/i, "numbers");
    await pickAgent();
    await userEvent.type(screen.getByLabelText(/^trigger word$/i), " @Fduv ");
    await userEvent.click(screen.getByRole("button", { name: /^connect$/i }));

    const sheet = await screen.findByRole("dialog", { name: "Link numbers" });
    expect(sent(seen, "POST")).toEqual({
      name: "numbers",
      provider: "whatsapp",
      agent_id: "a1",
      trigger_word: "@Fduv",
    });
    expect(
      await within(sheet).findByRole("button", { name: "Show a QR code" }),
    ).toBeInTheDocument();
    await userEvent.click(within(sheet).getByRole("button", { name: "Open the channel" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/channels/w1"));
  });
});

describe("the list, at its edges", () => {
  const waiter = (n: number) => ({
    sender_ref: `U${n}`,
    sender_name: `p${n}`,
    seen_count: 1,
    first_seen: STAMP,
    last_seen: STAMP,
    channel_id: "s1",
    channel_name: "Acme Slack",
    channel_provider: "slack",
  });

  it("says a count past the queue's first page is at least that", async () => {
    brain({
      ...team(["channel:read"]),
      ...listed(acme, support),
      "GET /teams/{id}/senders/pending": {
        body: { items: [waiter(1), waiter(2)], next_cursor: "more" },
      },
    });
    at();
    await screen.findByText("Acme Slack");
    const link = await within(rowOf("Acme Slack")).findByRole("link", {
      name: "At least 2 people waiting on Acme Slack",
    });
    expect(link).toHaveTextContent("2+");
    expect(within(rowOf("support")).getByText("0+")).toBeInTheDocument();
  });

  it("says Never only to someone whose count is every conversation", async () => {
    const unused = { ...support, last_message_at: null };
    brain({ ...team([]), ...listed(unused) });
    at();
    await screen.findByText("support");
    expect(screen.queryByText("Never")).toBeNull();
  });

  it("says Never to someone who reads every conversation", async () => {
    const unused = { ...support, last_message_at: null };
    brain({ ...team(["session:read_all"]), ...listed(unused) });
    at();
    await screen.findByText("support");
    expect(within(rowOf("support")).getByText("Never")).toBeInTheDocument();
  });

  it("titles each agent's chip, whose name it may cut, and keeps two of one name", async () => {
    const twins = { ...acme, bot_count: 2, bot_agents: ["A rather long agent name", "Twin"] };
    const both = { ...twins, bot_agents: ["Twin", "Twin"] };
    brain({ ...team([]), ...listed(twins, { ...both, id: "s2", name: "Other" }) });
    at();
    const row = rowOf(await screen.findByText("Acme Slack").then((e) => e.textContent ?? ""));
    expect(within(row).getByText("A rather long agent name")).toHaveAttribute(
      "title",
      "A rather long agent name",
    );
    expect(within(rowOf("Other")).getAllByText("Twin")).toHaveLength(2);
  });

  it("offers a way back from a platform the team has no channel on", async () => {
    brain({ ...team([]), ...listed(acme) });
    const router = at("/ui/channels/?platform=telegram");
    expect(await screen.findByText("No Telegram channels")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Show all channels" }));
    expect(await screen.findByText("Acme Slack")).toBeInTheDocument();
    expect(router.state.location.search).toEqual({});
  });

  it("keeps the chips while the address filters to the team's one platform", async () => {
    brain({ ...team([]), ...listed(acme) });
    at("/ui/channels/?platform=slack");
    expect(await screen.findByRole("button", { name: "All 1" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Slack 1" })).toHaveAttribute("aria-pressed", "true");
  });

  it("shows no chips for one platform and no filter", async () => {
    brain({ ...team([]), ...listed(acme) });
    at();
    await screen.findByText("Acme Slack");
    expect(screen.queryByRole("button", { name: "All 1" })).toBeNull();
  });

  it("says when the team has more channels than it reads", async () => {
    let n = 0;
    brain({
      ...team([]),
      "GET /teams/{id}/channels": () => {
        n++;
        return {
          body: { items: [{ ...support, id: `c${n}`, name: `ch${n}` }], next_cursor: `x${n}` },
        };
      },
    });
    at();
    expect(await screen.findByRole("note")).toHaveTextContent(
      `Showing the first ${MAX_PAGES} channels: the team has more than this page reads.`,
    );
    expect(n).toBe(MAX_PAGES);
  });

  // A brain from before bots were counted sends neither field: its list
  // says nothing of them rather than "No bots".
  it("says nothing of bots a brain did not count, and their number when only that came", async () => {
    const { bot_count: _n, bot_agents: _a, ...uncounted } = acme;
    const { bot_agents: _b, ...counted } = { ...acme, id: "s2", name: "Counted" };
    brain({
      ...team(["channel:read"]),
      ...listed(uncounted, counted),
      "GET /teams/{id}/senders/pending": { body: { items: [] } },
    });
    at();
    await screen.findByText("Acme Slack");
    await within(rowOf("Acme Slack")).findByText("0");
    expect(within(rowOf("Acme Slack")).queryByText("No bots")).toBeNull();
    expect(within(rowOf("Acme Slack")).getByText("—")).toBeInTheDocument();
    expect(within(rowOf("Counted")).getByText("4 bots")).toBeInTheDocument();
  });

  it("keys two chips of one name apart, with no warning", async () => {
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    onTestFinished(() => errors.mockRestore());
    const both = { ...acme, bot_count: 2, bot_agents: ["Twin", "Twin"] };
    brain({ ...team([]), ...listed(both) });
    at();
    await screen.findByText("Acme Slack");
    expect(within(rowOf("Acme Slack")).getAllByText("Twin")).toHaveLength(2);
    expect(errors.mock.calls.flat().join(" ")).not.toMatch(/same key/i);
  });

  it("has nothing axe finds wrong, chips and all", async () => {
    brain({ ...team(["channel:write", "session:read_all"]), ...listed(acme, support) });
    at();
    await screen.findByText("Acme Slack");
    expect(await axeProblems()).toEqual([]);
  });
});

describe("a channel just connected", () => {
  // While Connect is out, the sheet can't be dismissed: the answer may hold
  // a secret shown only once. Once shown, Escape asks, then closes on the
  // list, and the secret is gone.
  it("stays open until the brain answers, then closes on the list when dismissed twice", async () => {
    let answer: (r: object) => void = () => {};
    const seen = brain({
      ...team(["channel:write"]),
      ...AGENTS,
      "GET /teams/{id}/channels": () => ({
        body: { items: sent(seen, "POST") ? [support] : [] },
      }),
      "POST /teams/{id}/channels": () =>
        new Promise((resolve) => {
          answer = resolve;
        }),
    });
    const router = at();
    await connect(/custom webhook/i, "support");
    await pickAgent();
    await userEvent.click(screen.getByRole("button", { name: /^connect$/i }));
    await waitFor(() => expect(sent(seen, "POST")).toBeDefined());

    await userEvent.keyboard("{Escape}");
    await userEvent.keyboard("{Escape}");
    expect(screen.getByRole("dialog", { name: "Connect a channel" })).toBeInTheDocument();

    answer({ status: 201, body: { ...support, signing_secret: GENERATED } });
    expect(await screen.findByText(GENERATED)).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    expect(await screen.findByText(/can't be shown again once this closes/i)).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.queryByText(GENERATED)).toBeNull();
    expect(router.state.location.pathname).toMatch(/^\/ui\/channels\/?$/);
  });

  // Dismissed, the sheet leaves the person on the list, the new channel in
  // it; only its own button opens the channel.
  it("stays on the list when its result is dismissed, and opens the channel from Done", async () => {
    const telegram = { ...support, id: "t1", provider: "telegram", name: "Support TG" };
    const seen = brain({
      ...team(["channel:write"]),
      ...AGENTS,
      "GET /teams/{id}/channels": () => ({
        body: { items: sent(seen, "POST") ? [telegram] : [] },
      }),
      "POST /teams/{id}/channels": { status: 201, body: { ...telegram, connected: true } },
    });
    const router = at();
    const open = async () => {
      await connect(/telegram/i, "Support TG");
      await pickAgent();
      await userEvent.type(screen.getByLabelText(/^bot token$/i), "1:TEST");
      await userEvent.click(screen.getByRole("button", { name: /^connect$/i }));
      await screen.findByRole("button", { name: "Done" });
    };

    await open();
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(router.state.location.pathname).toMatch(/^\/ui\/channels\/?$/);

    await open();
    await userEvent.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/ui/channels/t1"));
  });
});

describe("the list, read again", () => {
  it("keeps its rows when a later read fails", async () => {
    let reads = 0;
    brain({
      ...team([]),
      "GET /teams/{id}/channels": () =>
        ++reads === 1
          ? { body: { items: [acme, support] } }
          : { status: 500, text: "the database went away" },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    showAt("/ui/channels/", [["/ui/channels/", Route]], false, client);
    expect(await screen.findByText("Acme Slack")).toBeInTheDocument();
    await act(() => client.refetchQueries());
    await waitFor(() => expect(failedLines()).not.toEqual([]));
    expect(reads).toBe(2);
    expect(screen.getByText("Acme Slack")).toBeInTheDocument();
    expect(failedLines()).toEqual([
      expect.stringContaining(
        "Couldn't refresh the channels: what is shown may be out of date. The brain said: the database went away.",
      ),
    ]);
    expect(screen.queryByText(/^Couldn't load/)).toBeNull();
  });
});

describe("the list, while it is read", () => {
  it("says so, by name, in place of the table", async () => {
    brain({ ...team([]), "GET /teams/{id}/channels": () => new Promise<never>(() => {}) });
    at();
    expect(await screen.findByRole("status", { name: "Loading channels" })).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
  });

  // Both leave the counts a dash; only a failure says so, with a retry.
  it("tells a queue it couldn't read from one it may not read", async () => {
    brain({
      ...team(["channel:read"]),
      ...listed(acme),
      "GET /teams/{id}/senders/pending": { status: 500, text: "the queue is down" },
    });
    at();
    await waitFor(() =>
      expect(failedLines()).toEqual([
        expect.stringContaining(
          "Couldn't read who waits on each channel. The brain said: the queue is down.",
        ),
      ]),
    );
    expect(within(rowOf("Acme Slack")).getByText("—")).toBeInTheDocument();
  });

  it("says nothing of a queue it may not read", async () => {
    const seen = brain({ ...team([]), ...listed(acme) });
    at();
    await screen.findByText("Acme Slack");
    expect(within(rowOf("Acme Slack")).getByText("—")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(seen.some((x) => x.path.includes("/senders/pending"))).toBe(false);
  });

  it("gives the number of bots counted when none is named", async () => {
    brain({ ...team([]), ...listed({ ...acme, bot_count: 2, bot_agents: [] }) });
    at();
    await screen.findByText("Acme Slack");
    expect(within(rowOf("Acme Slack")).getByText("2 bots")).toBeInTheDocument();
    expect(within(rowOf("Acme Slack")).queryByText("No bots")).toBeNull();
  });
});

describe("connecting, to a screen reader", () => {
  it("has nothing axe finds wrong on either step, or on a secret shown once", async () => {
    brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(),
      "POST /teams/{id}/channels": { status: 201, body: { ...support, signing_secret: GENERATED } },
    });
    at();
    stubScroll();
    await userEvent.click(await screen.findByRole("button", { name: /connect a channel/i }));
    await screen.findByRole("dialog", { name: "Connect a channel" });
    expect(await axeProblems()).toEqual([]);
    await userEvent.click(screen.getByRole("radio", { name: /custom webhook/i }));
    await userEvent.type(screen.getByLabelText(/^name$/i), "support");
    await userEvent.click(screen.getByRole("button", { name: "Next" }));
    await pickAgent();
    expect(await axeProblems()).toEqual([]);
    await userEvent.click(screen.getByRole("button", { name: /^connect$/i }));
    expect(await screen.findByText(GENERATED)).toBeInTheDocument();
    expect(await axeProblems()).toEqual([]);
  });
});

describe("who waits, under the team's queue", () => {
  // The counts sit under ["pending", team], which letting someone in or
  // removing someone invalidates: this pins the key; the approvals page's
  // tests drive the action itself.
  it("is read again when the team's queue is", async () => {
    let reads = 0;
    brain({
      ...team(["channel:read"]),
      ...listed(acme),
      "GET /teams/{id}/senders/pending": () => {
        reads++;
        return { body: { items: [] } };
      },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    showAt("/ui/channels/", [["/ui/channels/", Route]], false, client);
    await waitFor(() => expect(reads).toBe(1));
    await act(() => client.invalidateQueries({ queryKey: ["pending", TEAM] }));
    await waitFor(() => expect(reads).toBe(2));
  });
});

describe("the connect sheet, opened again", () => {
  it("opens on its first step, wherever it was left", async () => {
    brain({ ...team(["channel:write"]), ...AGENTS, ...listed() });
    at();
    await connect(/telegram/i, "Support TG");
    expect(await screen.findByLabelText(/^bot token$/i)).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await userEvent.click(screen.getByRole("button", { name: /connect a channel/i }));
    expect(await screen.findByText(/Step 1 of 2/)).toBeInTheDocument();
    expect(screen.getByLabelText(/^name$/i)).toHaveValue("");
  });
});

describe("connecting, while the brain answers", () => {
  // Nothing closes it and nothing takes it back a step until the answer
  // comes: it may hold a secret shown once. It says why.
  it("stays open, says it waits, and holds Back, then shows the answer", async () => {
    let answer: (r: object) => void = () => {};
    brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(),
      "POST /teams/{id}/channels": () =>
        new Promise((resolve) => {
          answer = resolve;
        }),
    });
    at();
    await connect(/custom webhook/i, "support");
    await pickAgent();
    await userEvent.click(screen.getByRole("button", { name: /^connect$/i }));
    const sheet = screen.getByRole("dialog", { name: "Connect a channel" });
    expect(await within(sheet).findByRole("status")).toHaveTextContent(
      "Waiting for the brain's answer.",
    );
    expect(within(sheet).getByRole("button", { name: "Back" })).toBeDisabled();
    await userEvent.keyboard("{Escape}");
    await userEvent.click(within(sheet).getByRole("button", { name: "Close" }));
    expect(screen.getByRole("dialog", { name: "Connect a channel" })).toBe(sheet);

    answer({ status: 201, body: { ...support, signing_secret: GENERATED } });
    expect(await screen.findByText(GENERATED)).toBeInTheDocument();
  });

  it("has nothing axe finds wrong in the warning a dismissal gives", async () => {
    brain({ ...team(["channel:write"]), ...AGENTS, ...listed() });
    at();
    await connect(/telegram/i, "Support TG");
    await userEvent.type(screen.getByLabelText(/^bot token$/i), "1:HALF");
    await userEvent.keyboard("{Escape}");
    await screen.findByText(/forgotten once this closes/);
    expect(await axeProblems()).toEqual([]);
  });
});

describe("no channels, read again", () => {
  // An empty list read again that fails still says so, above "No channels yet".
  it("says the refresh failed above the empty state", async () => {
    let down = false;
    brain({
      ...team([]),
      "GET /teams/{id}/channels": () =>
        down ? { status: 500, text: "the database went away" } : { body: { items: [] } },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    showAt("/ui/channels/", [["/ui/channels/", Route]], false, client);
    expect(await screen.findByText("No channels yet")).toBeInTheDocument();
    down = true;
    await act(() => client.refetchQueries());
    await waitFor(() => expect(failedLines()).not.toEqual([]));
    expect(screen.getByText("No channels yet")).toBeInTheDocument();
    expect(failedLines()).toEqual([
      expect.stringContaining("Couldn't refresh the channels: what is shown may be out of date."),
    ]);
  });
});

describe("connecting, with the request out", () => {
  const hung = () => new Promise<never>(() => {});

  // A click outside is a dismissal like Escape: it waits for the answer too.
  it("stays open on a click outside it", async () => {
    brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(),
      "POST /teams/{id}/channels": hung,
    });
    at();
    await connect(/custom webhook/i, "support");
    await pickAgent();
    await userEvent.click(screen.getByRole("button", { name: /^connect$/i }));
    const sheet = screen.getByRole("dialog", { name: "Connect a channel" });
    await within(sheet).findByText(/Waiting for the brain's answer/);
    await userEvent.pointer({
      keys: "[MouseLeft]",
      target: document.querySelector("[data-slot=sheet-overlay]") as HTMLElement,
    });
    expect(screen.getByRole("dialog", { name: "Connect a channel" })).toBe(sheet);
  });

  // Two presses before the sheet has drawn its wait send one request, not two.
  it("sends once for two presses together", async () => {
    const seen = brain({
      ...team(["channel:write"]),
      ...AGENTS,
      ...listed(),
      "POST /teams/{id}/channels": hung,
    });
    at();
    await connect(/custom webhook/i, "support");
    await pickAgent();
    const form = screen
      .getByRole("button", { name: /^connect$/i })
      .closest("form") as HTMLFormElement;
    act(() => {
      fireEvent.submit(form);
      fireEvent.submit(form);
    });
    await screen.findByText(/Waiting for the brain's answer/);
    expect(seen.filter((x) => x.method === "POST")).toHaveLength(1);
  });
});
