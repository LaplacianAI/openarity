/**
 * Who is signed in, and which team is being looked at.
 *
 * Neither is something the brain stores for us. There is no "current team"
 * endpoint — a person can belong to several — so the choice lives here and is
 * remembered per tab. The signed-in principal comes from /whoami, which is
 * also the cheapest way to find out whether the token still works.
 */
import { useQuery } from "@tanstack/react-query";
import { useEffect, useState, useSyncExternalStore } from "react";

import { onSessionExpired } from "./client";
import { fetchAuthConfig, fetchWhoami, getTeam, listTeams } from "./index";
import { refreshSession } from "./oidc";
import { getSession, getToken, setSession, subscribeToken } from "./token";
import type { Whoami } from "./types";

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
 * A team's id as the brain writes it. A link's `?team=`, and what is kept in
 * the tab, are the reader's to type: only this shape is put in a path.
 */
const TEAM_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

export function isTeamId(v: string): boolean {
  return TEAM_ID.test(v);
}

/**
 * One team read by its id, for a team the first page of the list does not
 * hold: a super admin's list comes a page at a time. Open only when the brain
 * answers for that very team and it is not deleted (only a super admin is
 * shown a deleted one).
 */
export function useTeamOutsideList(teamId: string | null, wanted: boolean) {
  const token = useToken();
  const probe = useQuery({
    queryKey: ["teams", "one", teamId],
    queryFn: () => getTeam(teamId as string),
    enabled: Boolean(token) && teamId !== null && isTeamId(teamId) && wanted,
    retry: false,
  });
  const open = probe.data !== undefined && probe.data.id === teamId && !probe.data.deleted_at;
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
  // The chosen team once it is known to be the reader's; none while it is
  // read on its own; else the first.
  const known =
    listed || outside.open ? chosen : outside.probe.isLoading ? null : (items[0]?.id ?? null);

  return {
    teamId: known,
    teams: items,
    /** The list has more than its first page: a team not in it may still be the reader's. */
    more,
    // isLoading, not isPending: a probe that is not wanted is pending for ever.
    isPending: teams.isPending || outside.probe.isLoading,
    // Failed with nothing to show: a failed refetch keeps the list it had.
    isError: teams.isError && teams.data === undefined,
    error: teams.error,
    retry: () => void teams.refetch(),
    choose: chooseTeam,
  };
}

/** Who is signed in, as /whoami says: one read, which every screen shares. */
const whoami = {
  queryKey: ["whoami"],
  queryFn: ({ signal }: { signal: AbortSignal }) => fetchWhoami(signal),
};

/**
 * Who is signed in, from /whoami, which the shell reads already, and whether
 * reading it failed, so a page can say why it offers less.
 */
export function useWhoami() {
  const { data: me, isError } = useQuery(whoami);
  return {
    id: me?.id ?? null,
    /** The name agents and teams call them by, null for none or not read yet. */
    name: me?.name || null,
    /** They set the name themselves, rather than their sign-in. */
    nameChosen: me?.name_chosen === true,
    email: me?.email || null,
    /** What their account is known by: its email, else its sign-in id. */
    account: me ? me.email || me.subject || null : null,
    failed: isError,
  };
}

/**
 * The teams the signed-in person is a member of. A super admin's list of
 * teams (useCurrentTeam) holds every team there is, and what only a member can
 * do, such as linking a computer, they can do in these alone.
 */
export function useMemberTeams() {
  return useQuery({ ...whoami, select: (me: Whoami) => me.teams });
}

/** The signed-in user's id, or null until it is known. */
export function useMe(): string | null {
  return useWhoami().id;
}
