import { useQuery } from "@tanstack/react-query";

import { listMembers } from "@/api";
import type { Member } from "@/api/types";

/** The team's members as a screen can know them: still being read, read, or not readable. */
export type Members =
  | { known: "reading" }
  | { known: "unread" }
  | { known: "read"; items: Member[] };

/**
 * The team's members, read once for every screen that names who a sender
 * speaks as. Every member may read them, where the directory needs
 * user:read. The read itself is given too, for its failure line.
 */
export function useTeamMembers(teamId: string | null, enabled = true) {
  const read = useQuery({
    queryKey: ["members", teamId],
    queryFn: () => listMembers(teamId as string),
    enabled: Boolean(teamId) && enabled,
  });
  const members: Members = read.data
    ? { known: "read", items: read.data.items }
    : read.isError
      ? { known: "unread" }
      : { known: "reading" };
  return { read, members };
}
