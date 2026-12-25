/**
 * The People page's address and words: what the address holds, read as
 * filters, what a person who never spoke is shown as, here and on a channel's
 * Let in list alike, and how a line agents know of someone is told.
 */
import type { KnownLine, PersonKind } from "@/api/types";
import { clampBytes, MAX_QUERY_BYTES } from "@/lib/text";

/** The filters in the address, so a filtered list can be linked to and comes back on reload. */
export type PeopleSearch = {
  q?: string | undefined;
  kind?: PersonKind | undefined;
  channel?: string | undefined;
};

const KINDS: PersonKind[] = ["signin", "channel", "bot"];

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** What the address holds, read as filters: anything else is no filter. */
export function peopleSearch(search: Record<string, unknown>): PeopleSearch {
  // A linked search longer than the brain takes is cut, as the box cuts one
  // typed; what is left must still hold something but spaces.
  const cut = typeof search.q === "string" ? clampBytes(search.q, MAX_QUERY_BYTES) : "";
  const q = cut.trim() !== "" ? cut : undefined;
  const kind = KINDS.find((k) => k === search.kind);
  const channel =
    typeof search.channel === "string" && UUID.test(search.channel) ? search.channel : undefined;
  return { q, kind, channel };
}

/** A person with no last_spoke_at: they have said nothing where the list looks. */
export const NEVER_SPOKE = "Never spoke";

/** The most characters a line about someone may have: memory.AboutChars in the brain. */
export const KNOWN_MAX = 200;

/** What the platform calls a chat, or, until that is read, which channel it is on: never its id. */
export function chatName(c: { chat: string | null; channel: string }): string {
  return c.chat ?? `a chat in ${c.channel}`;
}

/** A day as a person writes it, with the year only when it is another one. */
export function dayOf(iso: string, now = new Date()): string {
  // A date with no time is that day wherever it is read, not midnight in UTC.
  const d = new Date(/^\d{4}-\d{2}-\d{2}$/.test(iso) ? `${iso}T00:00:00` : iso);
  return d.toLocaleDateString(undefined, {
    day: "numeric",
    month: "short",
    ...(d.getFullYear() === now.getFullYear() ? {} : { year: "numeric" }),
  });
}

/** Whose word a line about someone is, before where it is from. */
export function whoseWord(line: KnownLine): string {
  const { learned_by: agent, said_by: said } = line.about;
  if (agent) return said ? `${agent}, from what ${said} said` : `Learned by ${agent}`;
  return said ? `Written by ${said}` : "Written by hand";
}

/** What an app of the platform's cannot say of a chat for want of a scope, said in words. */
export function notSaid(scopes: string[]): string {
  return scopes.some((s) => s.startsWith("channels:") || s.startsWith("groups:"))
    ? "see who is in a channel"
    : "see what people are called";
}
