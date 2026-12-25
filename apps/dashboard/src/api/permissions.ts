/**
 * What the signed-in person may do in the current team.
 *
 * The brain is the authority — every route checks for itself — so this only
 * decides what a screen offers. A button the brain would refuse is worse
 * than no button: it fails after the form was filled in.
 *
 * Permission names are data in the brain, granted to roles per team; nothing
 * here knows which role holds which. A screen asks for the permission its
 * route needs, by name.
 */
import { useQuery } from "@tanstack/react-query";

import { getPermissions } from "./index";

/** Changing a team's settings, and which servers it trusts. */
export const TEAM_SETTINGS = "team:settings";

export type Permissions = {
  /** True when the brain says this person holds the permission in the team. */
  can: (permission: string) => boolean;
  /** Not yet known: a screen shows no write action rather than one that flickers. */
  isPending: boolean;
  /**
   * True only when the brain said so. Unlike `can`, a failed read offers
   * nothing: what it gates is deleting a team, not a write that names its
   * own refusal.
   */
  superAdmin: boolean;
};

/**
 * Reading a team's channels' people: who waits to be let in, who was, and the
 * team's People page. An account is a phone number or a platform's id, so it
 * is read as a channel's senders are.
 */
export const CHANNEL_READ = "channel:read";

/** Reading every conversation in a team, and so who is in its chats and what is said of them. */
export const READ_ALL = "session:read_all";

/** Reading, and changing by hand, what a team's agents remember. */
export const MEMORY_READ = "memory:read";
export const MEMORY_WRITE = "memory:write";

/** Connecting a channel, turning the app on, and changing either and its bots. */
export const CHANNEL_WRITE = "channel:write";

/** What starting a run takes in a team. */
export const RUN_WRITE = "run:write";

export function usePermissions(teamId: string | null): Permissions {
  const query = useQuery({
    queryKey: ["permissions", teamId],
    queryFn: ({ signal }) => getPermissions(teamId as string, signal),
    enabled: Boolean(teamId),
    staleTime: 60_000,
  });

  return {
    can: (permission) => {
      // An older brain without the route, or a failed read, offers every
      // action and leaves the refusal to the brain, which names it. Hiding
      // everything would make a working install look read-only.
      if (query.isError) return true;
      const data = query.data;
      return Boolean(data && (data.super_admin || data.actions.includes(permission)));
    },
    isPending: query.isPending && Boolean(teamId),
    superAdmin: query.data?.super_admin === true,
  };
}
