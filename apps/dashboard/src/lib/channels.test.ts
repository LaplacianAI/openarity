import { describe, expect, it } from "vitest";

import type { Bot, ListedChannel } from "@/api/types";
import {
  botChanges,
  botRequest,
  CONNECTABLE,
  channelNameProblem,
  channelNameRule,
  channelRequest,
  channelState,
  credentialsOf,
  DEVICE,
  EMPTY_BOT,
  hasBots,
  hasGroups,
  hasTokens,
  hasWord,
  hasWords,
  hookAddress,
  hookPath,
  isQuiet,
  onlyMembers,
  PLATFORMS,
  providerName,
  SLACK_PLACEHOLDER_URL,
  setWebhookCommand,
  slackManifestURL,
  triggerWordOK,
  WHATSAPP,
  wordProblem,
  wordsOverlap,
} from "@/lib/channels";
import { MAX_NAME_CHARS } from "@/lib/text";

const STAMP = "2026-12-19T09:00:00Z";
const PASTED = " pasted secret ";
const HOOK_URL = "https://hooks.example.com/hooks/custom/c1";

const support: ListedChannel = {
  id: "c1",
  team_id: "t1",
  provider: "custom",
  name: "support",
  last_message_at: STAMP,
  sessions_24h: 3,
  can_reply: false,
  takes_reply_url: false,
};

describe("connecting a channel", () => {
  const draft = {
    name: " support ",
    provider: " custom ",
    agent: { id: "a1", name: "triage" },
    ownSecret: false,
    secret: "",
    botToken: "",
    answersIn: "everywhere" as const,
    notify: true,
    mine: false,
    triggerWord: "",
  };

  // A person's own number answers where they chose and tells strangers
  // nothing; the bot's own sends neither setting, so the brain's defaults stand.
  it("sends where a channel answers and its notices only when they differ", () => {
    const wa = { ...draft, provider: "whatsapp" };
    expect(channelRequest(wa)).toEqual({ name: "support", agent_id: "a1", provider: "whatsapp" });
    expect(
      channelRequest({ ...wa, mine: true, answersIn: "groups", triggerWord: "@Fduv" }),
    ).toEqual({
      name: "support",
      agent_id: "a1",
      provider: "whatsapp",
      answers_in: "groups",
      notify_strangers: false,
      trigger_word: "@Fduv",
    });
    expect(channelRequest({ ...wa, notify: false, answersIn: "direct" })).toEqual({
      name: "support",
      agent_id: "a1",
      provider: "whatsapp",
      answers_in: "direct",
      notify_strangers: false,
    });
  });

  // On someone's own number the word is what keeps the agent quiet, so a
  // channel marked as theirs is not made without one; a word is sent trimmed,
  // and only for WhatsApp, the one provider called by a word.
  it("sends the trigger word, and asks for one on a number that is yours", () => {
    const wa = { ...draft, provider: "whatsapp" };
    expect(channelRequest({ ...wa, mine: true })).toBe(
      "Pick the word that calls the agent, such as @Fduv.",
    );
    expect(channelRequest({ ...wa, mine: true, triggerWord: "  @Fduv " })).toEqual({
      name: "support",
      agent_id: "a1",
      provider: "whatsapp",
      notify_strangers: false,
      trigger_word: "@Fduv",
    });
    expect(channelRequest({ ...wa, triggerWord: "two words" })).toMatch(/one word/);
    expect(channelRequest({ ...draft, triggerWord: "@Fduv" })).toEqual({
      name: "support",
      agent_id: "a1",
      provider: "custom",
    });
  });

  // Every channel names the agent that answers it, and none is picked for you.
  it("asks for the agent that answers it", () => {
    expect(channelRequest({ ...draft, agent: null })).toBe(
      "Choose the agent that answers the channel.",
    );
  });

  // A custom webhook cannot tell strangers anything, so it never says so.
  it("sends no notices setting for a provider that sends none", () => {
    expect(channelRequest({ ...draft, notify: false })).toEqual({
      name: "support",
      agent_id: "a1",
      provider: "custom",
    });
  });

  // A linked number has no webhook to sign: no secret is sent, even one typed
  // before the provider was changed.
  it("sends a WhatsApp channel with no secret", () => {
    expect(
      channelRequest({ ...draft, provider: "whatsapp", ownSecret: true, secret: "typed" }),
    ).toEqual({ name: "support", agent_id: "a1", provider: "whatsapp" });
  });

  it("trims the name and provider, and leaves the secret to the brain", () => {
    expect(channelRequest(draft)).toEqual({ name: "support", agent_id: "a1", provider: "custom" });
  });

  it("sends nothing typed in the secret field once the box is unticked", () => {
    expect(channelRequest({ ...draft, secret: "left behind" })).toEqual({
      name: "support",
      agent_id: "a1",
      provider: "custom",
    });
  });

  // Trimming a credential changes it, and the provider would sign with the
  // untrimmed one: every webhook would then fail its signature.
  it("sends the provider's secret exactly as typed", () => {
    expect(channelRequest({ ...draft, ownSecret: true, secret: PASTED })).toEqual({
      name: "support",
      agent_id: "a1",
      provider: "custom",
      signing_secret: PASTED,
    });
  });

  it.each([
    [{ ...draft, name: "  " }, /needs a name/],
    [{ ...draft, name: "x".repeat(201) }, /at most 200/],
    [{ ...draft, provider: " " }, /platform/],
    [{ ...draft, ownSecret: true, secret: "   " }, /signing secret/],
  ])("refuses %o before asking the brain", (d, said) => {
    expect(channelRequest(d)).toMatch(said);
  });

  it("sends a Telegram bot token as a credential, and no signing secret", () => {
    const tg = { ...draft, provider: "telegram", botToken: " 123:TEST-ONLY " };
    expect(channelRequest({ ...tg, ownSecret: true, secret: "ignored" })).toEqual({
      name: "support",
      agent_id: "a1",
      provider: "telegram",
      credentials: { bot_token: "123:TEST-ONLY" },
    });
    expect(channelRequest({ ...tg, botToken: "  " })).toMatch(/bot token/i);
    expect(channelRequest({ ...draft, botToken: "left behind" })).toEqual({
      name: "support",
      agent_id: "a1",
      provider: "custom",
    });
  });

  it("sends Slack's bot token as a credential and its own secret as typed", () => {
    const sl = { ...draft, provider: "slack", botToken: " xoxb-TEST-ONLY ", secret: " s3cret " };
    expect(channelRequest(sl)).toEqual({
      name: "support",
      agent_id: "a1",
      provider: "slack",
      signing_secret: " s3cret ",
      credentials: { bot_token: "xoxb-TEST-ONLY" },
    });
    expect(channelRequest({ ...sl, botToken: " " })).toMatch(/bot token/i);
    expect(channelRequest({ ...sl, secret: " " })).toMatch(/signing secret/i);
  });

  it("names the platforms by the names people know them by", () => {
    expect(CONNECTABLE).toEqual(["slack", "telegram", "whatsapp", "custom"]);
    expect(PLATFORMS).toEqual([...CONNECTABLE, "device", "dashboard"]);
    expect(providerName("device")).toBe("Openarity app");
    expect(providerName("whatsapp")).toBe("WhatsApp");
    expect(providerName("dashboard")).toBe("Dashboard");
    expect(providerName("discord")).toBe("discord");
  });
});

describe("a trigger word", () => {
  it.each([
    ["@Fduv", true],
    ["bot7", true],
    ["@", false],
    ["@@@", false],
    ["", false],
    ["two words", false],
    ["tab\there", false],
    ["zero​width", false],
    ["a".repeat(32), true],
    ["a".repeat(33), false],
    ["é".repeat(32), true],
  ])("%j is one the brain takes: %s", (w, ok) => {
    expect(triggerWordOK(w)).toBe(ok);
  });

  // The brain's own cases (gateway.TestHasWordFindsTheWordAsAWordOfItsOwn).
  it.each([
    ["@Fduv what now?", true],
    ["hey @fduv?", true],
    ["(@FDUV) summarise", true],
    ["ok @Fduv", true],
    ["@Fduv", true],
    ["@Fduvx what now?", false],
    ["mail@Fduv", false],
    ["x@Fduv1", false],
    ["Fduv without the at", false],
    ["", false],
    ["two @Fduv and @Fduvs", true],
    ["é@Fduv is a word part", false],
  ])("%j holds @Fduv as a word: %s", (text, held) => {
    expect(hasWord(text, "@Fduv")).toBe(held);
    expect(hasWord(text, "")).toBe(false);
  });

  // gateway.TestWordsOverlapWhenOneMessageCouldCallBoth.
  it.each([
    ["@Dhars", "@dhars", true],
    ["@Dhars", "@Dharshini", false],
    ["@Fduv", "@Dhars", false],
    ["bot", "@bot", true],
    ["", "@Dhars", false],
  ])("%j and %j overlap: %s", (a, b, said) => {
    expect(wordsOverlap(a, b)).toBe(said);
    expect(wordsOverlap(b, a)).toBe(said);
  });

  const ledger = { id: "b1", name: "Ledger", trigger_word: "@bill" };
  const scout = { id: "b2", name: "Scout", trigger_word: null };

  it("is refused where another bot of the number could be called by it", () => {
    expect(wordProblem(WHATSAPP, "@Bill", [ledger])).toMatch(/could call Ledger too/);
    expect(wordProblem(WHATSAPP, "@billing", [ledger])).toBeNull();
  });

  it("is asked for when another bot of the number already answers without one", () => {
    expect(wordProblem(WHATSAPP, "", [scout])).toMatch(/Scout already answers every message/);
    expect(wordProblem(WHATSAPP, "", [ledger])).toBeNull();
    expect(wordProblem(WHATSAPP, "two words", [])).toMatch(/one word/);
  });

  // In the app a word is what people say, so nothing there speaks of a trigger,
  // a mark before it, or messages.
  it("is what people call a bot, where it is said aloud", () => {
    const coder = { id: "b1", name: "Coder bot", trigger_word: "Coder" };
    const said = [
      wordProblem(DEVICE, "two words", []),
      wordProblem(DEVICE, "", [scout]),
      wordProblem(DEVICE, "coder", [coder]),
    ];
    expect(said).toEqual([
      "What people call it is one word of at most 32 characters, with a letter or digit in it, such as Coder.",
      "Scout already hears what is for nobody else: say what people call this one.",
      "coder would call Coder bot too, whom people call Coder: pick another.",
    ]);
    expect(wordProblem(DEVICE, "Code", [coder])).toBeNull();
  });
});

const bot: Bot = {
  id: "b1",
  channel_id: "c1",
  team_id: "t1",
  provider: "slack",
  name: "Ledger",
  agent_id: "a1",
  agent_name: "Ledger",
  answers_in: "groups",
  trigger_word: null,
  bot_ref: "U1",
  first: false,
  created_at: STAMP,
};

describe("adding a bot", () => {
  const draft = { ...EMPTY_BOT, agent: { id: "a2", name: "Billing" } };

  it("asks for the agent first", () => {
    expect(botRequest("slack", EMPTY_BOT, [])).toMatch(/agent this bot speaks for/);
  });

  // Left out, the name is the agent's: the brain's default, not a copy of it here.
  it("sends the name only when one is typed, and where it answers only when not the default", () => {
    expect(botRequest("whatsapp", { ...draft, triggerWord: "@bill" }, [])).toEqual({
      agent_id: "a2",
      trigger_word: "@bill",
    });
    expect(
      botRequest(
        "whatsapp",
        { ...draft, name: " Bills ", answersIn: "direct", triggerWord: "@b" },
        [],
      ),
    ).toEqual({ agent_id: "a2", name: "Bills", answers_in: "direct", trigger_word: "@b" });
    expect(botRequest("whatsapp", { ...draft, name: "x".repeat(201) }, [])).toMatch(/at most 200/);
  });

  it("sends Slack's token trimmed and its signing secret as typed, and needs both", () => {
    const sl = { ...draft, botToken: " xoxb-1 ", secret: " s " };
    expect(botRequest("slack", sl, [])).toEqual({
      agent_id: "a2",
      credentials: { bot_token: "xoxb-1" },
      signing_secret: " s ",
    });
    expect(botRequest("slack", { ...sl, botToken: "" }, [])).toMatch(/bot token/);
    expect(botRequest("slack", { ...sl, secret: "" }, [])).toMatch(/signing secret/);
  });

  it("sends Telegram's token alone, and needs it", () => {
    expect(botRequest("telegram", { ...draft, botToken: " 1:T ", secret: "x" }, [])).toEqual({
      agent_id: "a2",
      credentials: { bot_token: "1:T" },
    });
    expect(botRequest("telegram", draft, [])).toMatch(/BotFather/);
  });

  it("checks a WhatsApp word against the number's other bots, and refuses a platform with none", () => {
    expect(
      botRequest("whatsapp", { ...draft, triggerWord: "@Bill" }, [
        { ...bot, trigger_word: "@bill" },
      ]),
    ).toMatch(/could call Ledger/);
    expect(botRequest("custom", draft, [])).toMatch(/has no bots/);
  });
});

describe("changing a bot", () => {
  const as = (patch: Partial<typeof EMPTY_BOT>) => ({
    ...EMPTY_BOT,
    agent: { id: "a1", name: "Ledger" },
    name: "Ledger",
    answersIn: "groups" as const,
    ...patch,
  });

  it("sends only what changed, and says when nothing did", () => {
    expect(botChanges("slack", bot, as({}), [])).toBe("Nothing has changed.");
    expect(botChanges("slack", bot, as({ name: " Ledger 2 " }), [])).toEqual({ name: "Ledger 2" });
    expect(botChanges("slack", bot, as({ agent: { id: "a9", name: "C" } }), [])).toEqual({
      agent_id: "a9",
    });
    expect(botChanges("slack", bot, as({ answersIn: "direct" }), [])).toEqual({
      answers_in: "direct",
    });
    expect(botChanges("slack", bot, as({ name: " " }), [])).toMatch(/needs a name/);
  });

  // The brain keeps a bot's token and signing secret together.
  it("sends a new token, and a new signing secret only with it", () => {
    expect(botChanges("slack", bot, as({ botToken: " xoxb-2 ", secret: " s " }), [])).toEqual({
      credentials: { bot_token: "xoxb-2" },
      signing_secret: " s ",
    });
    expect(botChanges("slack", bot, as({ secret: "s" }), [])).toMatch(/goes with a new bot token/);
    expect(botChanges("telegram", bot, as({ botToken: "1:T", secret: "s" }), [])).toEqual({
      credentials: { bot_token: "1:T" },
    });
  });

  // A WhatsApp bot is a word on a linked number: it has no token to replace.
  it("sends no token for a platform whose bots have none", () => {
    const wa = { ...bot, provider: "whatsapp" };
    expect(botChanges("whatsapp", wa, as({ botToken: "x", secret: "s", name: "L" }), [])).toEqual({
      name: "L",
    });
    expect(botChanges("whatsapp", wa, as({ botToken: "x" }), [])).toBe("Nothing has changed.");
  });

  it("takes a WhatsApp word away with an empty one, and checks a new one", () => {
    const wa = { ...bot, provider: "whatsapp", trigger_word: "@bill" };
    expect(botChanges("whatsapp", wa, as({ triggerWord: "" }), [])).toEqual({ trigger_word: "" });
    expect(
      botChanges("whatsapp", wa, as({ triggerWord: "@help" }), [
        { id: "b9", name: "Helper", trigger_word: "@Help" },
      ]),
    ).toMatch(/could call Helper/);
    // An unchanged word is not checked again, whatever the others are.
    expect(botChanges("whatsapp", wa, as({ triggerWord: "@bill", name: "L" }), [])).toEqual({
      name: "L",
    });
  });
});

describe("addresses", () => {
  // Slack's create-from-manifest page, filled in: a bot that hears what it
  // is sent and what is said where it is, answers, and reads shared files.
  it("builds Slack's manifest link for the app", () => {
    const url = new URL(slackManifestURL("  acme  "));
    expect(url.origin + url.pathname).toBe("https://api.slack.com/apps");
    expect(url.searchParams.get("new_app")).toBe("1");
    const m = JSON.parse(url.searchParams.get("manifest_json") ?? "{}");
    expect(m.display_information.name).toBe("acme");
    expect(m.features.bot_user.display_name).toBe("acme");
    expect(m.features.app_home.messages_tab_read_only_enabled).toBe(false);
    expect(m.oauth_config.scopes.bot).toEqual([
      "channels:history",
      "groups:history",
      "im:history",
      "mpim:history",
      "chat:write",
      "files:read",
      "files:write",
      "im:write",
      "channels:read",
      "groups:read",
      "users:read",
    ]);
    expect(m.settings.event_subscriptions).toEqual({
      request_url: SLACK_PLACEHOLDER_URL,
      bot_events: ["message.channels", "message.groups", "message.im", "message.mpim"],
    });
    // The buttons under an approval answer through Interactivity, beside the events.
    expect(m.settings.interactivity).toEqual({
      is_enabled: true,
      request_url: `${SLACK_PLACEHOLDER_URL}/interactivity`,
    });
    expect(m.settings.socket_mode_enabled).toBe(false);
    const unnamed = JSON.parse(
      new URL(slackManifestURL(" ")).searchParams.get("manifest_json") ?? "{}",
    );
    expect(unnamed.display_information.name).toBe("Openarity");
    const long = JSON.parse(
      new URL(slackManifestURL("x".repeat(50))).searchParams.get("manifest_json") ?? "{}",
    );
    expect(long.display_information.name).toHaveLength(35);
  });

  it("names the path the provider posts to, or the brain's own URL when it has one", () => {
    expect(hookPath(support)).toBe("/hooks/custom/c1");
    expect(hookAddress({ ...support, hook_url: HOOK_URL })).toBe(HOOK_URL);
    expect(hookAddress(support)).toBe("/hooks/custom/c1");
  });

  // A secret this page cannot show again is a placeholder, as the token is.
  it("builds Telegram's command with the URL and the secret, or a placeholder for it", () => {
    const tg = { provider: "telegram", id: "t1", hook_url: "https://h/hooks/telegram/t1" };
    expect(setWebhookCommand({ ...tg, signing_secret: "oawh_x" })).toBe(
      [
        "curl https://api.telegram.org/bot<bot token>/setWebhook \\",
        "  -d url=https://h/hooks/telegram/t1 \\",
        "  -d secret_token=oawh_x \\",
        `  -d 'allowed_updates=["message"]'`,
      ].join("\n"),
    );
    expect(setWebhookCommand(tg)).toContain("secret_token=<its signing secret>");
  });
});

describe("how a channel is doing", () => {
  it.each([
    [{ last_message_at: STAMP, sessions_24h: 0 }, true, "quiet"],
    [{ last_message_at: STAMP, sessions_24h: 2 }, false, "receiving"],
    [{ last_message_at: null, sessions_24h: 0 }, false, "unused"],
  ] as const)("%o is quiet: %s, and %s", (patch, quiet, state) => {
    expect(isQuiet({ ...support, ...patch })).toBe(quiet);
    expect(channelState({ ...support, ...patch })).toBe(state);
  });

  it("holds bots only on the platforms that have them, and none on one it does not know", () => {
    expect(["slack", "telegram", "whatsapp", "device"].every(hasBots)).toBe(true);
    expect(hasBots("custom")).toBe(false);
    expect(hasBots("dashboard")).toBe(false);
    expect(hasBots("discord")).toBe(false);
    expect(hasBots("constructor")).toBe(false);
  });

  // Nobody waits to be let in where only the team writes, and a chat there is
  // one person's own, so where a bot answers is no choice.
  it("knows the channels only the team writes on, and that those have no groups", () => {
    expect(PLATFORMS.filter(onlyMembers)).toEqual(["device", "dashboard"]);
    expect(PLATFORMS.filter(hasGroups)).toEqual(["slack", "telegram", "whatsapp", "custom"]);
    expect(onlyMembers("discord")).toBe(false);
  });

  it("gives tokens to Slack's and Telegram's bots alone, and words to WhatsApp's and the app's", () => {
    expect(PLATFORMS.filter(hasTokens)).toEqual(["slack", "telegram"]);
    expect(PLATFORMS.filter(hasWords)).toEqual(["whatsapp", "device"]);
    for (const unknown of ["discord", "constructor", "toString"]) {
      expect(hasTokens(unknown)).toBe(false);
      expect(hasWords(unknown)).toBe(false);
      expect(credentialsOf(unknown, "t", "s")).toBeNull();
      expect(providerName(unknown)).toBe(unknown);
    }
  });

  it("asks each platform for what its bots are checked with, a token trimmed, a secret as typed", () => {
    expect(credentialsOf("telegram", "  ", "")).toBe("Paste the bot token from @BotFather.");
    expect(credentialsOf("telegram", " 1:T ", PASTED)).toEqual({
      credentials: { bot_token: "1:T" },
    });
    expect(credentialsOf("slack", "xoxb", " ")).toMatch(/signing secret/);
    expect(credentialsOf("slack", " xoxb ", PASTED)).toEqual({
      credentials: { bot_token: "xoxb" },
      signing_secret: PASTED,
    });
    expect(credentialsOf("whatsapp", "t", "s")).toBeNull();
  });

  it("counts a name's length in characters and refuses control characters, as the brain does", () => {
    const ascii = "a".repeat(MAX_NAME_CHARS);
    expect(channelNameProblem({ name: ascii, provider: "slack" })).toBeNull();
    expect(channelNameProblem({ name: `${ascii}a`, provider: "slack" })).toMatch(/at most/);
    // 200 three-byte characters are 600 bytes, and still a name.
    expect(channelNameProblem({ name: "界".repeat(MAX_NAME_CHARS), provider: "slack" })).toBeNull();
    // An emoji is two UTF-16 units but one character to the brain.
    expect(channelNameProblem({ name: "🙂".repeat(MAX_NAME_CHARS), provider: "slack" })).toBeNull();
    expect(
      channelNameProblem({ name: "🙂".repeat(MAX_NAME_CHARS + 1), provider: "slack" }),
    ).toMatch(/at most/);
    expect(channelNameRule("Acme\nSlack")).toMatch(/control/);
    expect(channelNameRule("Acme\u0000Slack")).toMatch(/control/);
    expect(channelNameRule("Acme\u2028Slack")).toMatch(/line breaks/);
    expect(
      botRequest(
        "telegram",
        { ...EMPTY_BOT, agent: { id: "a1", name: "Ledger" }, name: "a\tb", botToken: "t" },
        [],
      ),
    ).toMatch(/control/);
  });
});
