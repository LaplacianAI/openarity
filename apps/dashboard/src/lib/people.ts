/**
 * The People page's address and words: what the address holds, read as
 * filters, who may read the page, and what a person who never spoke is shown
 * as, here and on a channel's Let in list alike.
 */
import type { PersonKind } from "@/api/types";
import { clampBytes, MAX_QUERY_BYTES } from "@/lib/text";

/** The filters in the address, so a filtered list can be linked to and comes back on reload. */
export type PeopleSearch = {
  q?: string | undefined;
  kind?: PersonKind | undefined;
  channel?: string | undefined;
};

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** What the address holds, read as filters: anything else is no filter. */
export function peopleSearch(search: Record<string, unknown>): PeopleSearch {
  // A linked search longer than the brain takes is cut, as the box cuts one
  // typed; what is left must still hold something but spaces.
  const cut = typeof search.q === "string" ? clampBytes(search.q, MAX_QUERY_BYTES) : "";
  const q = cut.trim() !== "" ? cut : undefined;
  const kind = search.kind === "signin" || search.kind === "channel" ? search.kind : undefined;
  const channel =
    typeof search.channel === "string" && UUID.test(search.channel) ? search.channel : undefined;
  return { q, kind, channel };
}

/** What reading a team's people takes: accounts are phone numbers and platform ids, read as a channel's senders are. */
export const READ_PEOPLE = "channel:read";

/** A person with no last_spoke_at: they have said nothing where the list looks. */
export const NEVER_SPOKE = "Never spoke";
