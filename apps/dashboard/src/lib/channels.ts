/**
 * What connecting a channel and its bots sends, and the addresses a platform
 * is given: pure, so each rule is tested without a page.
 */
import type {
  AddBotRequest,
  AnswersIn,
  Bot,
  CreateChannelRequest,
  ListedChannel,
  UpdateBotRequest,
} from "@/api/types";
import type { Picked } from "@/components/picker";
import { chooseTheAgent } from "@/lib/ask";
import { NAME_RULE, notAName } from "@/lib/text";

/** A channel's platform, as the brain names its adapter. */
export type Provider = "slack" | "telegram" | "whatsapp" | "device" | "custom" | "dashboard";

export const CUSTOM = "custom" satisfies Provider;
export const SLACK = "slack" satisfies Provider;
export const TELEGRAM = "telegram" satisfies Provider;
export const WHATSAPP = "whatsapp" satisfies Provider;
/** The team's app on people's own computers: linked, never connected, and read there as it is written. */
export const DEVICE = "device" satisfies Provider;
/** The dashboard's own channel: made with the team, written to from the dashboard, never deleted. */
export const DASHBOARD = "dashboard" satisfies Provider;

/**
 * What a platform's bot is checked with: always its token, and a signing
 * secret where the platform signs with its own (Slack's), so the brain
 * cannot make one. Each is said, when missing, as where to find it.
 */
type Credentials =
  | { tokenMissing: string; signsOwn: false }
  | { tokenMissing: string; signsOwn: true; secretMissing: string };

/**
 * What each platform is, in one place: the name a person knows it by, the
 * line under it on the connect sheet, whether its channel holds bots, what a
 * bot is checked with, and whether its bots are words on one account. The
 * platforms with bots are the ones that can tell a sender nobody has let in
 * that they wait, so one flag says both, but for the app, where nobody waits
 * (onlyMembers). The dashboard is not connected: every team has it.
 */
export const PROVIDER_INFO: Record<
  Provider,
  {
    name: string;
    hint: string;
    bots: boolean;
    credentials: Credentials | null;
    words: boolean;
    /** Whether a person knows its channels by the platform ("in Slack"), not their name. */
    byPlatform: boolean;
  }
> = {
  slack: {
    name: "Slack",
    hint: "A workspace. Each bot is a Slack app in it.",
    bots: true,
    credentials: {
      tokenMissing: "Paste the bot token from the Slack app's OAuth & Permissions.",
      signsOwn: true,
      secretMissing: "Paste the signing secret from the Slack app's Basic Information.",
    },
    words: false,
    byPlatform: true,
  },
  telegram: {
    name: "Telegram",
    hint: "Bots from @BotFather, each its own token.",
    bots: true,
    credentials: { tokenMissing: "Paste the bot token from @BotFather.", signsOwn: false },
    words: false,
    byPlatform: true,
  },
  whatsapp: {
    name: "WhatsApp",
    hint: "One number, linked as a device. Its bots are words.",
    bots: true,
    credentials: null,
    words: true,
    byPlatform: true,
  },
  device: {
    name: "Openarity app",
    hint: "Everyone's own computer, linked. Its bots are names people say.",
    bots: true,
    credentials: null,
    words: true,
    byPlatform: true,
  },
  custom: {
    name: "Custom webhook",
    hint: "Your own system posts messages. No bots: one agent answers.",
    bots: false,
    credentials: null,
    words: false,
    byPlatform: false,
  },
  dashboard: {
    name: "Dashboard",
    hint: "Every team has it.",
    bots: false,
    credentials: null,
    words: false,
    byPlatform: false,
  },
};

/** The platforms a channel can be connected on, in the order the sheet offers them. */
export const CONNECTABLE = [
  SLACK,
  TELEGRAM,
  WHATSAPP,
  CUSTOM,
] as const satisfies readonly Provider[];

/** The platforms the list may be filtered to. The app is turned on where it is linked (ui.link.tsx). */
export const PLATFORMS = [...CONNECTABLE, DEVICE, DASHBOARD] as const satisfies readonly Provider[];

function info(provider: string) {
  return Object.hasOwn(PROVIDER_INFO, provider) ? PROVIDER_INFO[provider as Provider] : null;
}

/** The name a person knows a platform by; the adapter's own name for one this build lacks. */
export function providerName(provider: string): string {
  return info(provider)?.name ?? provider;
}

/**
 * Whether a channel on this platform holds bots, each speaking for an agent;
 * the same platforms can tell a sender nobody has let in that they wait.
 */
export function hasBots(provider: string): boolean {
  return info(provider)?.bots ?? false;
}

/** A channel as a person knows it: by its platform, where its name alone would not say. */
export function placeOf(channel: { provider: string; name: string }): string {
  const known = info(channel.provider);
  return known?.byPlatform ? known.name : channel.name;
}

/** Whether this platform's bots have a token of their own, which may be replaced. */
export function hasTokens(provider: string): boolean {
  return Boolean(info(provider)?.credentials);
}

/**
 * Whether who writes there is always someone of the team, known by their
 * sign-in: nobody waits to be let in, and nobody is told that they wait.
 */
export function onlyMembers(provider: string): boolean {
  return provider === DASHBOARD || provider === DEVICE;
}

/** Whether a chat there may hold several people, so that where a bot answers is a choice. */
export function hasGroups(provider: string): boolean {
  return !onlyMembers(provider);
}

/** Whether this platform's bots share one account and are told apart by a word. */
export function hasWords(provider: string): boolean {
  return info(provider)?.words ?? false;
}

/** Whether a bot's word is said aloud there, and not typed: it is then what people call the bot. */
export function saidAloud(provider: string): boolean {
  return provider === DEVICE;
}

/** The longest trigger word the brain takes, in characters. */
export const TRIGGER_WORD_MAX = 32;

function wordRule(provider: string): string {
  const [what, such] = saidAloud(provider)
    ? ["What people call it", "Coder"]
    : ["A trigger word", "@Fduv"];
  return `${what} is one word of at most ${TRIGGER_WORD_MAX} characters, with a letter or digit in it, such as ${such}.`;
}

/**
 * Whether the brain takes w as a trigger word: one word, with no space,
 * control or invisible formatting character in it (a zero-width space looks
 * like nothing and can't be typed), and a letter or digit. The brain's
 * gateway.ValidTriggerWord.
 */
export function triggerWordOK(w: string): boolean {
  return (
    [...w].length <= TRIGGER_WORD_MAX && !/[\s\p{Cc}\p{Cf}]/u.test(w) && /[\p{L}\p{N}]/u.test(w)
  );
}

const WORDY = /[\p{L}\p{N}]/u;

/**
 * Whether text holds word as a word of its own, whatever its capitals: no
 * letter or digit just before or after it. "@fduv, what now?" holds "@Fduv";
 * "@Fduvx" and "mail@Fduv" do not. The brain's gateway.HasWord.
 */
export function hasWord(text: string, word: string): boolean {
  if (word === "") return false;
  const want = word.toLowerCase();
  const chars = [...text];
  const width = [...word].length;
  for (let k = 0; k + width <= chars.length; k++) {
    if (
      chars
        .slice(k, k + width)
        .join("")
        .toLowerCase() !== want
    )
      continue;
    const before = chars[k - 1] ?? "";
    const after = chars[k + width] ?? "";
    if (!WORDY.test(before) && !WORDY.test(after)) return true;
  }
  return false;
}

/**
 * Whether one message could call both words: one holds the other as a word
 * of its own, as "@Bot" and "@bot" do. "@bill" and "@billing" do not: a letter
 * follows. The brain's gateway.WordsOverlap.
 */
export function wordsOverlap(a: string, b: string): boolean {
  return a !== "" && b !== "" && (hasWord(a, b) || hasWord(b, a));
}

/** Another bot on the same WhatsApp number, or in the team's app, as the word check needs it. */
export type WordHolder = { id: string; name: string; trigger_word: string | null };

/**
 * Why a bot can't have this word beside the others, or null when it can: the
 * rule for a word, then a word another bot's could be called with, then a
 * second bot with no word, which would answer what the first one does.
 */
export function wordProblem(provider: string, word: string, others: WordHolder[]): string | null {
  if (word !== "" && !triggerWordOK(word)) return wordRule(provider);
  const aloud = saidAloud(provider);
  for (const o of others) {
    const theirs = o.trigger_word ?? "";
    if (word === "" && theirs === "") {
      return aloud
        ? `${o.name} already hears what is for nobody else: say what people call this one.`
        : `${o.name} already answers every message without a word: give this bot one.`;
    }
    if (wordsOverlap(word, theirs)) {
      return aloud
        ? `${word} would call ${o.name} too, whom people call ${theirs}: pick another.`
        : `${word} could call ${o.name} too, whose word is ${theirs}: words match whatever their capitals, so pick another.`;
    }
  }
  return null;
}

export type ChannelDraft = {
  name: string;
  provider: string;
  /** The agent that answers it: every channel names one, and none is chosen for you. */
  agent: Picked | null;
  ownSecret: boolean;
  secret: string;
  /** Telegram's bot token, from @BotFather, or a Slack app's Bot User OAuth Token. */
  botToken: string;
  answersIn: AnswersIn;
  /** Whether strangers are told they wait, where the provider can tell them. */
  notify: boolean;
  /** A WhatsApp number that is the person's own: strangers are never told. */
  mine: boolean;
  /** WhatsApp's word that calls the agent, such as @Fduv; empty is none. */
  triggerWord: string;
};

export const EMPTY_CHANNEL: ChannelDraft = {
  name: "",
  provider: SLACK,
  agent: null,
  ownSecret: false,
  secret: "",
  botToken: "",
  answersIn: "everywhere",
  notify: true,
  mine: false,
  triggerWord: "",
};

/** Why the first step of connecting can't go on yet, or null: a platform and a name. */
export function channelNameProblem(d: Pick<ChannelDraft, "name" | "provider">): string | null {
  if (d.provider.trim() === "") return "Choose the platform.";
  return channelNameRule(d.name);
}

/** Why a channel can't be called this, as connecting or renaming it, or null. */
export function channelNameRule(raw: string): string | null {
  const name = raw.trim();
  if (name === "") return "A channel needs a name.";
  if (notAName(name)) return NAME_RULE;
  return null;
}

/**
 * Where it answers and whether strangers are told, as the request carries
 * them: only what differs from the brain's defaults, and the notices only
 * for a provider that sends them.
 */
function settingsOf(d: ChannelDraft, provider: string): Partial<CreateChannelRequest> {
  const out: Partial<CreateChannelRequest> = {};
  if (d.answersIn !== "everywhere") out.answers_in = d.answersIn;
  if (hasBots(provider) && (d.mine || !d.notify)) out.notify_strangers = false;
  if (hasWords(provider) && d.triggerWord.trim() !== "") out.trigger_word = d.triggerWord.trim();
  return out;
}

/**
 * What a Slack or Telegram account is checked with, as a request carries it,
 * or the sentence saying what is missing. The token is trimmed, as a token
 * has no spaces in it; a signing secret goes exactly as typed, as trimming a
 * credential changes it. Where the platform signs with no secret of its own,
 * the brain generates one. null for a platform that asks for neither.
 */
export function credentialsOf(
  provider: string,
  token: string,
  secret: string,
): { credentials: Record<string, string>; signing_secret?: string } | string | null {
  const asks = info(provider)?.credentials;
  if (!asks) return null;
  const t = token.trim();
  if (t === "") return asks.tokenMissing;
  if (!asks.signsOwn) return { credentials: { bot_token: t } };
  if (secret.trim() === "") return asks.secretMissing;
  return { credentials: { bot_token: t }, signing_secret: secret };
}

/**
 * The request the form sends, or the sentence saying why it cannot. The
 * secret is sent exactly as typed — trimming a credential changes it — and
 * left out entirely unless the provider issued one, so the brain generates it.
 * Telegram's secret is always the brain's to generate, and it needs the bot
 * token, which has no spaces in it, so the ones pasted around it are dropped.
 */
export function channelRequest(d: ChannelDraft): CreateChannelRequest | string {
  const named = channelNameProblem(d);
  if (named) return named;
  const name = d.name.trim();
  const provider = d.provider.trim();
  if (!d.agent) return chooseTheAgent("the channel");
  const settings = { ...settingsOf(d, provider), agent_id: d.agent.id };
  // A linked number has no webhook to sign; it is paired once the channel is made.
  if (hasWords(provider)) {
    const word = d.triggerWord.trim();
    // Without a word, the agent on someone's own number answers every
    // direct chat and every tag of them, as them.
    if (d.mine && word === "") return "Pick the word that calls the agent, such as @Fduv.";
    if (word !== "" && !triggerWordOK(word)) return wordRule(provider);
    return { name, provider, ...settings };
  }
  const creds = credentialsOf(provider, d.botToken, d.secret);
  if (typeof creds === "string") return creds;
  if (creds) return { name, provider, ...creds, ...settings };
  if (!d.ownSecret) return { name, provider, ...settings };
  if (d.secret.trim() === "")
    return "Paste the provider's signing secret, or let the brain make one.";
  return { name, provider, signing_secret: d.secret, ...settings };
}

/** A bot as the add and edit sheets hold it while it is typed. */
export type BotDraft = {
  agent: Picked | null;
  /** Empty takes the agent's name, on add. */
  name: string;
  answersIn: AnswersIn;
  /** WhatsApp only. */
  triggerWord: string;
  /** Slack's or Telegram's bot token; empty on edit keeps the one it has. */
  botToken: string;
  /** Slack's signing secret; on edit, only with a new token. */
  secret: string;
};

export const EMPTY_BOT: BotDraft = {
  agent: null,
  name: "",
  answersIn: "everywhere",
  triggerWord: "",
  botToken: "",
  secret: "",
};

/** A bot's own values, as the edit sheet starts from them. */
export function draftOf(b: Bot): BotDraft {
  return {
    agent: { id: b.agent_id, name: b.agent_name },
    name: b.name,
    answersIn: b.answers_in,
    triggerWord: b.trigger_word ?? "",
    botToken: "",
    secret: "",
  };
}

/** Why the name can't be sent, or null; empty is allowed where the agent's is taken instead. */
function nameProblem(name: string, required: boolean): string | null {
  if (required && name === "") return "A bot needs a name.";
  if (notAName(name)) return NAME_RULE;
  return null;
}

/**
 * The bot an add sends, or the sentence saying why it can't be sent: the
 * agent first, then what the platform asks for. Credentials go exactly as the
 * channel's do: a token trimmed, a signing secret as typed. others are the
 * channel's bots, for a WhatsApp word.
 */
export function botRequest(
  provider: string,
  d: BotDraft,
  others: WordHolder[],
): AddBotRequest | string {
  if (!d.agent) return "Choose the agent this bot speaks for.";
  const name = d.name.trim();
  const named = nameProblem(name, false);
  if (named) return named;
  const out: AddBotRequest = { agent_id: d.agent.id };
  if (name !== "") out.name = name;
  if (d.answersIn !== "everywhere") out.answers_in = d.answersIn;
  if (hasWords(provider)) {
    const word = d.triggerWord.trim();
    const problem = wordProblem(provider, word, others);
    if (problem) return problem;
    if (word !== "") out.trigger_word = word;
    return out;
  }
  const creds = credentialsOf(provider, d.botToken, d.secret);
  if (typeof creds === "string") return creds;
  if (creds) return { ...out, ...creds };
  return `A ${providerName(provider)} channel has no bots.`;
}

/**
 * What an edit sends: only what differs from the bot as it is, or the
 * sentence saying why nothing can be sent. A new signing secret goes only with
 * a new token, as the brain keeps the two together.
 */
export function botChanges(
  provider: string,
  bot: Bot,
  d: BotDraft,
  others: WordHolder[],
): UpdateBotRequest | string {
  const out: UpdateBotRequest = {};
  const name = d.name.trim();
  const named = nameProblem(name, true);
  if (named) return named;
  if (name !== bot.name) out.name = name;
  if (d.agent && d.agent.id !== bot.agent_id) out.agent_id = d.agent.id;
  if (d.answersIn !== bot.answers_in) out.answers_in = d.answersIn;
  if (hasWords(provider)) {
    const word = d.triggerWord.trim();
    if (word !== (bot.trigger_word ?? "")) {
      const problem = wordProblem(provider, word, others);
      if (problem) return problem;
      out.trigger_word = word;
    }
  }
  // Only a platform whose bots have tokens takes a new one.
  const asks = info(provider)?.credentials;
  const token = asks ? d.botToken.trim() : "";
  if (asks && token === "" && d.secret.trim() !== "")
    return "A new signing secret goes with a new bot token: paste the token too.";
  if (token !== "") {
    out.credentials = { bot_token: token };
    if (asks?.signsOwn && d.secret.trim() !== "") out.signing_secret = d.secret;
  }
  if (Object.keys(out).length === 0) return "Nothing has changed.";
  return out;
}

/**
 * Where a Slack bot's buttons answer: beside its events, on the same hook.
 * Keep in step with slack.InteractivitySuffix in the brain.
 */
export const INTERACTIVITY = "/interactivity";

/**
 * Slack's own page for making an app from a manifest, filled in: a bot that
 * reads the messages it is sent and the channels it is in, answers, and
 * reads the files people share, with Interactivity on for the buttons under
 * an approval. It may also message a person directly and list the channels,
 * for a schedule that answers its maker or posts in a channel, and read the
 * names of the people in a channel. mpim:read is left out: it is needed only
 * in group messages, where an agent then knows those who have written, and a
 * team that wants more there adds it to its app (the docs say so). Slack will not
 * take events without a Request URL, and the real ones exist only once the
 * bot does, so the manifest holds placeholders the person replaces as the
 * last step.
 */
export const SLACK_PLACEHOLDER_URL = "https://example.com/replace-with-the-openarity-request-url";

export function slackManifestURL(appName: string): string {
  const name = appName.trim().slice(0, 35) || "Openarity";
  const manifest = {
    display_information: {
      name,
      description: "The team's agents, answering in Slack.",
    },
    features: {
      app_home: {
        home_tab_enabled: false,
        messages_tab_enabled: true,
        messages_tab_read_only_enabled: false,
      },
      bot_user: { display_name: name, always_online: true },
    },
    oauth_config: {
      scopes: {
        bot: [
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
        ],
      },
    },
    settings: {
      event_subscriptions: {
        request_url: SLACK_PLACEHOLDER_URL,
        bot_events: ["message.channels", "message.groups", "message.im", "message.mpim"],
      },
      interactivity: {
        is_enabled: true,
        request_url: `${SLACK_PLACEHOLDER_URL}${INTERACTIVITY}`,
      },
      org_deploy_enabled: false,
      socket_mode_enabled: false,
      token_rotation_enabled: false,
    },
  };
  return `https://api.slack.com/apps?new_app=1&manifest_json=${encodeURIComponent(JSON.stringify(manifest))}`;
}

/** Where the provider sends this channel's or bot's webhooks, on the brain's webhook listener. */
export function hookPath(c: { provider: string; id: string }): string {
  return `/hooks/${c.provider}/${c.id}`;
}

/**
 * The address to give the provider: the brain's own full URL when it knows
 * its public address, else the path alone. Never a URL built here from the
 * page's origin: the dashboard and the webhook listener are different hosts.
 */
export function hookAddress(c: { provider: string; id: string; hook_url?: string }): string {
  return c.hook_url ?? hookPath(c);
}

/**
 * The step Telegram leaves to the person: pointing the bot here. The bot
 * token is a placeholder; this page never has it after the form, and a
 * secret it can't show again is a placeholder too.
 */
export function setWebhookCommand(c: {
  provider: string;
  id: string;
  hook_url?: string;
  signing_secret?: string;
}): string {
  return [
    "curl https://api.telegram.org/bot<bot token>/setWebhook \\",
    `  -d url=${hookAddress(c)} \\`,
    `  -d secret_token=${c.signing_secret ?? "<its signing secret>"} \\`,
    `  -d 'allowed_updates=["message"]'`,
  ].join("\n");
}

/**
 * Used before, and silent for the last day. A channel never used is not
 * quiet: nothing has been sent to it yet.
 */
export function isQuiet(c: ListedChannel): boolean {
  return c.last_message_at !== null && c.sessions_24h === 0;
}

/** How a channel is doing, from what it has carried: an icon and a word, never colour alone. */
export type ChannelState = "receiving" | "quiet" | "unused";

export function channelState(c: ListedChannel): ChannelState {
  if (c.last_message_at === null) return "unused";
  return isQuiet(c) ? "quiet" : "receiving";
}

/** The other bots of a channel, for a word check: all of them but the one being edited. */
export function othersThan(bots: Bot[], id?: string): WordHolder[] {
  return bots.filter((b) => b.id !== id);
}
