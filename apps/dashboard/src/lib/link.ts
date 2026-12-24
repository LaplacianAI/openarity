/**
 * Linking the computer a person is at: what the app sent the browser here
 * with, and the address the browser goes back to. Pure, so each rule is
 * tested without a page.
 */
import type { DeviceChannel, DevicePlatform } from "@/api/types";
import { notAName } from "@/lib/text";

/** What the app asks for as it opens the page. */
export type LinkAsk = {
  /** The computer's name, as its owner knows it. */
  name: string;
  platform: DevicePlatform;
  /** Where the app listens on this computer, on 127.0.0.1 and nowhere else. */
  port: number;
  /** The SHA-256 of a secret the app keeps: whoever has the pass alone links nothing. */
  challenge: string;
  /** The app's own word, handed back so that it knows the answer is to what it asked. */
  state: string;
};

/** Each system, as a person says "this …" of a computer that runs it. */
const DEVICE_WORDS: Record<DevicePlatform, string> = {
  macos: "Mac",
  windows: "PC",
  linux: "computer",
  ios: "device",
  android: "phone",
};

export function deviceWord(platform: DevicePlatform): string {
  return DEVICE_WORDS[platform];
}

/**
 * A search value as text. The router reads "53211" as a number, and a Mac may
 * well be called "2024".
 */
function text(v: unknown): string {
  return typeof v === "string" || typeof v === "number" ? String(v).trim() : "";
}

/**
 * What the app sent, or null where any of it is missing or not what an app
 * sends: the page was opened by hand, or with half an address, and must not
 * link anything.
 */
export function linkAsk(search: Record<string, unknown>): LinkAsk | null {
  const name = text(search.name);
  const platform = text(search.platform);
  const port = Number(text(search.port));
  const challenge = text(search.challenge);
  const state = text(search.state);
  if (name === "" || notAName(name) || !Object.hasOwn(DEVICE_WORDS, platform)) return null;
  // Below 1024 is the system's own, which no app listens on.
  if (!Number.isInteger(port) || port < 1024 || port > 65_535) return null;
  if (!/^[\w-]{43}$/.test(challenge) || !/^[\w-]{16,128}$/.test(state)) return null;
  return { name, platform: platform as DevicePlatform, port, challenge, state };
}

/**
 * Where the browser hands the app its pass. It takes a port and never an
 * address, so a link someone else made up can send a pass to nobody's
 * computer but the one it is opened on.
 */
export function appAddress(port: number, pass: string, state: string): string {
  if (!Number.isInteger(port) || port < 1024 || port > 65_535) {
    throw new Error(`${port} is no port an app listens on`);
  }
  return `http://127.0.0.1:${port}/linked?${new URLSearchParams({ pass, state })}`;
}

/** How many agents are named before the rest are counted. */
const NAMED = 3;

/** Who answers on a channel, as a sentence names them: "Helper, Coder and 4 more". */
export function whoAnswers(channel: Pick<DeviceChannel, "bots">): string {
  const agents = channel.bots.map((b) => b.agent);
  const named = agents.length > NAMED + 1 ? agents.slice(0, NAMED) : agents;
  const more = agents.length - named.length;
  return new Intl.ListFormat("en", { style: "long", type: "conjunction" }).format(
    more > 0 ? [...named, `${more} more`] : named,
  );
}
