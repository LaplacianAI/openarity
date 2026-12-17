/** Reading the team's agents one at a time. */
import { skipToken, useQuery } from "@tanstack/react-query";

import { getAgent } from "@/api";

/**
 * One agent of the team, read by its id as it is now: its current name, or
 * an error for one deleted since or not in the team. Nothing is read for no
 * team or no id. Not retried: a missing agent stays missing.
 */
export function useAgent(teamId: string | null, id: string | undefined) {
  return useQuery({
    queryKey: ["agent", teamId, id],
    queryFn: teamId !== null && id ? () => getAgent(teamId, id) : skipToken,
    retry: false,
  });
}
