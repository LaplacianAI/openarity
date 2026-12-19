/**
 * The People page's address and words: what the address holds, read as
 * filters, and what a person who never spoke is shown as, here and on a
 * channel's Let in list alike.
 */
import type { PersonKind } from "@/api/types";

/** The filters in the address, so a filtered list can be linked to and comes back on reload. */
export type PeopleSearch = {
  q?: string | undefined;
  kind?: PersonKind | undefined;
  channel?: string | undefined;
};

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** What the address holds, read as filters: anything else is no filter. */
export function peopleSearch(search: Record<string, unknown>): PeopleSearch {
  const q = typeof search.q === "string" && search.q.trim() !== "" ? search.q : undefined;
  const kind = search.kind === "signin" || search.kind === "channel" ? search.kind : undefined;
  const channel =
    typeof search.channel === "string" && UUID.test(search.channel) ? search.channel : undefined;
  return { q, kind, channel };
}

/** A person with no last_spoke_at: they have said nothing where the list looks. */
export const NEVER_SPOKE = "Never spoke";

/** The longest search the brain takes, in bytes of UTF-8. */
export const MAX_QUERY_BYTES = 200;

/**
 * text cut to at most max bytes of UTF-8, never inside a character: what a
 * search box keeps of what is typed or pasted, so the brain never refuses it.
 */
export function clampBytes(text: string, max: number): string {
  const encoder = new TextEncoder();
  if (encoder.encode(text).length <= max) return text;
  let out = "";
  let used = 0;
  for (const ch of text) {
    const n = encoder.encode(ch).length;
    if (used + n > max) break;
    out += ch;
    used += n;
  }
  return out;
}
