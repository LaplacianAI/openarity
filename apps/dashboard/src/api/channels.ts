import { useQuery } from "@tanstack/react-query";

import { listChannels } from "@/api";
import type { ListedChannel } from "@/api/types";

/** The most pages of channels read to find one: far past any team's channels. */
const MAX_PAGES = 20;

/**
 * One channel of the team. The brain lists channels but has no read of one,
 * so the page reads the team's list, which a team keeps to a handful, and
 * finds it there; the list screen shares what it reads.
 */
export function useTeamChannels(teamId: string | null) {
  return useQuery({
    queryKey: ["channels", teamId, "all"],
    queryFn: async () => {
      const all: ListedChannel[] = [];
      let cursor: string | null = null;
      for (let i = 0; i < MAX_PAGES; i++) {
        const page = await listChannels(teamId as string, cursor);
        all.push(...page.items);
        if (!page.next_cursor) break;
        cursor = page.next_cursor;
      }
      return all;
    },
    enabled: Boolean(teamId),
  });
}
