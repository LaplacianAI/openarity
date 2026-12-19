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
  const members: Members = read.data
    ? { known: "read", items: read.data.items }
    : !on
      ? { known: "off" }
      : read.isError
        ? { known: "unread" }
        : { known: "reading" };
  return { read, members };
}
