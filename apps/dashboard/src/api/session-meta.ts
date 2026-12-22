import { queryOptions } from "@tanstack/react-query";

import { ApiError } from "./client";
import { getSession } from "./index";
import type { Session } from "./types";

/**
 * A conversation's own details, as one cached read for every screen that asks:
 * null for one the reader may not see, or that is gone.
 */
export function sessionMeta(teamId: string | null, sessionId: string) {
  return queryOptions({
    queryKey: ["sessions", teamId, sessionId, "meta"],
    queryFn: async (): Promise<Session | null> => {
      try {
        return await getSession(teamId as string, sessionId);
      } catch (err) {
        if (err instanceof ApiError && err.status === 404) return null;
        throw err;
      }
    },
  });
}
