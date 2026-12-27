/**
 * What the reader's schedules and watchers did that they have not seen: a
 * failed, skipped or missed fire, a page that could not be read, an answer
 * kept in a schedule's own conversation. Read by the Needs you badge and the
 * Schedules screen's News view from one query.
 */
import { useQuery } from "@tanstack/react-query";

import { getScheduledNews } from "./index";
import { usePermissions } from "./permissions";

export const READ_SCHEDULES = "schedule:read";
export const WRITE_SCHEDULES = "schedule:write";
export const MANAGE_SCHEDULES = "schedule:manage";

export type TriggerKind = "schedule" | "watcher";

type Team = string | null;
const noun = (kind: TriggerKind) => (kind === "schedule" ? "schedules" : "watchers");

/** The query keys the schedule and watcher screens share, so a write refreshes what it changed. */
export const triggerKeys = {
  all: (kind: TriggerKind, teamId: Team) => [noun(kind), teamId] as const,
  one: (kind: TriggerKind, teamId: Team, id: string) => [noun(kind), teamId, id] as const,
  lists: (kind: TriggerKind, teamId: Team) => [noun(kind), teamId, "list"] as const,
  list: (kind: TriggerKind, teamId: Team, all: boolean) =>
    [noun(kind), teamId, "list", all] as const,
  /** A schedule's fires, or a watcher's looks and deliveries. */
  history: (kind: TriggerKind, teamId: Team, id: string) =>
    [kind === "schedule" ? "schedule-fires" : "watcher-checks", teamId, id] as const,
  news: (teamId: Team) => ["scheduled-news", teamId] as const,
  /** The next times a rule says, as typed. */
  preview: (teamId: Team, rule: string) => ["schedule-preview", teamId, rule] as const,
  /** Where one may answer, for its agent and a search. */
  places: (teamId: Team, agentId: string | null, q: string) =>
    ["schedule-targets", teamId, agentId, q] as const,
  /** Whether an agent can answer in a place already picked. */
  place: (teamId: Team, agentId: string | null, place: string) =>
    ["schedule-targets", teamId, agentId, "picked", place] as const,
  settings: (teamId: Team) => ["schedule-settings", teamId] as const,
};

export function useScheduledNews(
  teamId: string | null,
  every = 60_000,
  background = false,
  /** 0 reads it again for this reader, whatever another holds. */
  staleTime = Math.min(every, 30_000),
) {
  const perms = usePermissions(teamId);
  return useQuery({
    queryKey: triggerKeys.news(teamId),
    queryFn: ({ signal }) => getScheduledNews(teamId as string, signal),
    enabled: Boolean(teamId) && !perms.isPending && perms.can(READ_SCHEDULES),
    staleTime,
    refetchInterval: every,
    refetchIntervalInBackground: background,
  });
}

/** The badge: a count, "50+" past a page, or null for none. */
export function newsBadge(news: { count: number; more: boolean } | undefined): string | null {
  if (!news || news.count === 0) return null;
  return `${news.count}${news.more ? "+" : ""}`;
}
