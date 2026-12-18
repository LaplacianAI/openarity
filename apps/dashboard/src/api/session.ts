/**
 * Who is signed in, and which team is being looked at.
 *
 * Neither is something the brain stores for us. There is no "current team"
 * endpoint — a person can belong to several — so the choice lives here and is
 * remembered per tab. The signed-in principal comes from /whoami, which is
 * also the cheapest way to find out whether the token still works.
 */
import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState, useSyncExternalStore } from "react";

import { ApiError, onSessionExpired } from "./client";
import { fetchAuthConfig, fetchWhoami, getTeam, listTeams } from "./index";
import { refreshSession } from "./oidc";
import { getSession, getToken, setSession, subscribeToken } from "./token";

const TEAM_KEY = "openarity.team";

/*
 * The chosen team is one value for the whole tab, not one per screen: every
 * caller of useCurrentTeam reads it from here, so choosing a team in the top
 * bar moves every screen that is open, not only the picker.
 */
const teamListeners = new Set<() => void>();

function readChosen(): string | null {
  try {
    return window.sessionStorage.getItem(TEAM_KEY);
  } catch {
    return chosenHere;
  }
}

// What was chosen when storage refuses it: remembered for this page only.
let chosenHere: string | null = null;

function chooseTeam(teamId: string) {
  chosenHere = teamId;
  try {
    window.sessionStorage.setItem(TEAM_KEY, teamId);
  } catch {
    // Remembered for this page only; the default still applies on reload.
  }
  for (const l of teamListeners) l();
}

function subscribeTeam(l: () => void) {
  teamListeners.add(l);
  return () => {
    teamListeners.delete(l);
  };
}

/**
 * Teaches the client how to renew a session, once the brain has said which
 * provider to renew it against.
 *
 * Registered from a hook rather than at module load because the issuer is not
 * known until /auth/config has answered — and a development token has no
 * provider at all, in which case a 401 is final and the renewer says so by
 * returning false.
 */
export function useSessionRenewal() {
  const config = useAuthConfig();
  const oidc = config.data?.oidc;

  useEffect(() => {
    if (!oidc) {
      onSessionExpired(null);
      return;
    }

    onSessionExpired(async () => {
      const refresh = getSession()?.refresh;
      if (!refresh) return false;
      try {
        setSession(await refreshSession(oidc.issuer, oidc.client_id, refresh));
        return true;
      } catch {
        // A refresh token the provider will not honour is a session that is
        // over. Clearing it here puts the sign-in screen up once, rather than
        // leaving every screen to fail separately.
        setSession(null);
        return false;
      }
    });

    return () => onSessionExpired(null);
  }, [oidc]);
}

export function useAuthConfig() {
  return useQuery({
    queryKey: ["auth-config"],
    queryFn: ({ signal }) => fetchAuthConfig(signal),
    staleTime: Number.POSITIVE_INFINITY,
  });
}

/** Re-renders whichever screens care when a token arrives or is refused. */
export function useToken(): string | null {
  const [token, setLocal] = useState<string | null>(() => getToken());
  useEffect(() => subscribeToken(() => setLocal(getToken())), []);
  return token;
}

/**
 * Drops the remembered team, for when it no longer exists. The next read of
 * the teams list falls back to the first one.
 */
export function forgetTeam() {
  chosenHere = null;
  try {
    window.sessionStorage.removeItem(TEAM_KEY);
  } catch {
    // Nothing was remembered.
  }
  for (const l of teamListeners) l();
}

/**
 * One team read by its id, for a team the first page of the list does not
 * hold: a super admin's list comes a page at a time. A deleted team, which
 * only a super admin is shown, is not one to open.
 */
function useTeamOutsideList(teamId: string | null, wanted: boolean) {
  const token = useToken();
  const probe = useQuery({
    queryKey: ["teams", "one", teamId],
    queryFn: () => getTeam(teamId as string),
    enabled: Boolean(token) && teamId !== null && wanted,
    retry: false,
  });
  const open = probe.data !== undefined && !probe.data.deleted_at;
  return { probe, open };
}

/**
 * The team every other call is scoped to.
 *
 * Defaults to the first the brain returns rather than making the operator
 * choose before anything can be shown — most installs have exactly one, and
 * being asked to pick from a list of one is a worse first screen than a list
 * of senders. A team chosen past the list's first page (a super admin's) is
 * read on its own; until it is, there is no team rather than the wrong one.
 */
export function useCurrentTeam() {
  const token = useToken();
  const teams = useQuery({
    queryKey: ["teams"],
    queryFn: () => listTeams(),
    enabled: Boolean(token),
  });

  const chosen = useSyncExternalStore(subscribeTeam, readChosen);

  const items = teams.data?.items ?? [];
  const more = Boolean(teams.data?.next_cursor);
  const listed = chosen !== null && items.some((t) => t.id === chosen);
  const outside = useTeamOutsideList(chosen, !listed && more);
  const known = listed
    ? chosen
    : outside.open
      ? chosen
      : outside.probe.isLoading
        ? null
        : (items[0]?.id ?? null);

  return {
    teamId: known,
    teams: items,
    /** The list has more than its first page: a team not in it may still be the reader's. */
    more,
    // isLoading, not isPending: a probe that is not wanted is pending for ever.
    isPending: teams.isPending || outside.probe.isLoading,
    isError: teams.isError,
    error: teams.error,
    retry: () => void teams.refetch(),
    choose: chooseTeam,
  };
}

/** Where a link that names a team stands: opened, still opening, not the reader's, or not known. */
export type LinkedTeam =
  | { status: "open"; teamId: string | null }
  | { status: "opening" }
  | { status: "elsewhere" }
  | { status: "failed"; what: string; error: unknown; retry: () => void };

/**
 * The team a link names (`?team=`), chosen once it is known to be the
 * reader's, and nothing read for any other team before; the team already
 * open when the link names none. `onChosen` is told once it is the one open,
 * so the link can let go of it.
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
  const chosenFor = useRef<string | null>(null);
  const told = useRef(onChosen);
  told.current = onChosen;
  useEffect(() => {
    if (asked === undefined || !theirs) return;
    if (asked === teamId) {
      told.current();
      return;
    }
    // Once for each team a link names: another team chosen meanwhile is not undone.
    if (chosenFor.current === asked) return;
    chosenFor.current = asked;
    choose(asked);
  }, [asked, theirs, teamId, choose]);

  if (current.isError && (asked !== undefined || current.teamId === null)) {
    return { status: "failed", what: "your teams", error: current.error, retry: current.retry };
  }
  if (asked === undefined) {
    return current.isPending ? { status: "opening" } : { status: "open", teamId: current.teamId };
  }
  if (theirs) {
    // Chosen once already, and another team picked since: that choice stands.
    return asked === teamId || chosenFor.current === asked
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

/** One string field of /whoami's answer, if it carries it. */
function fieldOf(whoami: unknown, name: "id" | "email" | "subject"): string | null {
  if (typeof whoami !== "object" || whoami === null || !(name in whoami)) return null;
  const v = (whoami as Record<string, unknown>)[name];
  return typeof v === "string" ? v : null;
}

/**
 * The signed-in user's id, from /whoami, which the shell reads already, and
 * whether reading it failed, so a page can say why it offers less.
 */
export function useWhoami(): { id: string | null; label: string | null; failed: boolean } {
  const whoami = useQuery({ queryKey: ["whoami"], queryFn: ({ signal }) => fetchWhoami(signal) });
  const label = fieldOf(whoami.data, "email") ?? fieldOf(whoami.data, "subject");
  return { id: fieldOf(whoami.data, "id"), label, failed: whoami.isError };
}

/** The signed-in user's id, or null until it is known. */
export function useMe(): string | null {
  return useWhoami().id;
}
