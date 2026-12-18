/**
 * The team a link names (`?team=`), and nothing read for any other team
 * before it is the one open. A link names a team by its id; the reader may
 * be in it, may not be, or (a super admin) may have it past the first page
 * of their list, where it is read on its own.
 */
import { useEffect, useEffectEvent, useState } from "react";

import { ApiError } from "./client";
import { isTeamId, useCurrentTeam, useTeamOutsideList } from "./session";

/** Where a link that names a team stands: opened, still opening, not the reader's, or not known. */
export type LinkedTeam =
  | { status: "open"; teamId: string | null }
  | { status: "opening" }
  | { status: "elsewhere" }
  | { status: "failed"; what: string; error: unknown; retry: () => void };

/**
 * Chooses the team a link names once it is known to be the reader's, once
 * for each time a link names it: a team picked by hand meanwhile stands, and
 * a later link to the same team chooses it again. `onChosen` is told once it
 * is the team open, so the link can let go of it. With no team named, the
 * team already open.
 */
export function useLinkedTeam(asked: string | undefined, onChosen: () => void): LinkedTeam {
  const current = useCurrentTeam();
  const listed = asked !== undefined && current.teams.some((t) => t.id === asked);
  const outside = useTeamOutsideList(
    asked ?? null,
    asked !== undefined && !listed && current.more && !current.isPending,
  );
  const theirs = listed || outside.open;
  const { choose, teamId } = current;
  // The link's team this page chose: state, so what is drawn follows it.
  const [chosenFor, setChosenFor] = useState<string | null>(null);
  const chosen = useEffectEvent(onChosen);
  useEffect(() => {
    if (asked === undefined) {
      // The link was let go of: one followed later chooses afresh.
      setChosenFor(null);
      return;
    }
    if (!theirs) return;
    if (asked === teamId) {
      chosen();
      return;
    }
    if (chosenFor === asked) return;
    setChosenFor(asked);
    choose(asked);
  }, [asked, theirs, teamId, choose, chosenFor]);

  if (current.isError && (asked !== undefined || current.teamId === null)) {
    return { status: "failed", what: "your teams", error: current.error, retry: current.retry };
  }
  if (asked === undefined) {
    return current.isPending ? { status: "opening" } : { status: "open", teamId: current.teamId };
  }
  // Not an id at all: nobody's team, and never put in a path.
  if (!isTeamId(asked)) return current.isPending ? { status: "opening" } : { status: "elsewhere" };
  if (theirs) {
    // Chosen once already, and another team picked since: that choice stands.
    return asked === teamId || chosenFor === asked
      ? { status: "open", teamId }
      : { status: "opening" };
  }
  if (current.isPending) return { status: "opening" };
  if (!current.more) return { status: "elsewhere" };
  if (outside.probe.isLoading) return { status: "opening" };
  const e = outside.probe.error;
  if (e !== null && !(e instanceof ApiError && (e.status === 403 || e.status === 404))) {
    return {
      status: "failed",
      what: "this team",
      error: e,
      retry: () => void outside.probe.refetch(),
    };
  }
  return { status: "elsewhere" };
}
