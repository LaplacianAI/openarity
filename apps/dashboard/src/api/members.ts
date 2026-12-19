import { useQuery } from "@tanstack/react-query";

import { listMembers } from "@/api";
import type { Member } from "@/api/types";

/**
 * The team's members as a screen can know them: not asked for (the reader
 * may not see what they would name), still being read, read, or not readable.
 */
export type Members =
  | { known: "off" }
  | { known: "reading" }
  | { known: "unread" }
  | { known: "read"; items: Member[] };

/**
 * The team's members, read once for every screen that names who a sender
 * speaks as. Every member may read them, where the directory needs
 * user:read. The read itself is given too, for its failure line.
 */
export function useTeamMembers(teamId: string | null, { when = true }: { when?: boolean } = {}) {
  const on = Boolean(teamId) && when;
  const read = useQuery({
    queryKey: ["members", teamId],
    queryFn: () => listMembers(teamId as string),
    enabled: on,
  });
  return { read, members: knownOf(on, read) };
}

/** What a screen knows of the members: off first, as a cache from another screen isn't asked for here. */
function knownOf(on: boolean, read: { data?: { items: Member[] }; isError: boolean }): Members {
  if (!on) return { known: "off" };
  if (read.data) return { known: "read", items: read.data.items };
  if (read.isError) return { known: "unread" };
  return { known: "reading" };
}
