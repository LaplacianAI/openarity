import { useQuery } from "@tanstack/react-query";

import { listBots, listChannels } from "@/api";
import type { Bot, ListedChannel, Page } from "@/api/types";

/** The most pages read for one whole list: far past any team's channels or a channel's bots. */
const MAX_PAGES = 20;

/** A whole list, and whether pages were left unread past the limit. */
export type Every<T> = { items: T[]; more: boolean };

/** Reads a list page by page, up to the limit, saying whether any was left. */
async function readEvery<T>(page: (cursor: string | null) => Promise<Page<T>>): Promise<Every<T>> {
  const items: T[] = [];
  let cursor: string | null = null;
  for (let i = 0; i < MAX_PAGES; i++) {
    const p = await page(cursor);
    items.push(...p.items);
    if (!p.next_cursor) return { items, more: false };
    cursor = p.next_cursor;
  }
  return { items, more: true };
}

/**
 * Every channel of the team. The brain lists channels but has no read of
 * one, so a page about one channel reads the team's list, which a team keeps
 * to a handful, and finds it there; every screen that needs the whole list
 * shares this one key and shape.
 */
export function useTeamChannels(teamId: string | null, enabled = true) {
  return useQuery({
    queryKey: ["channels", teamId, "every"],
    queryFn: () => readEvery<ListedChannel>((c) => listChannels(teamId as string, c)),
    enabled: Boolean(teamId) && enabled,
  });
}

/** Every bot of a channel: one to a few dozen, all shown. */
export function useBots(teamId: string, channelId: string) {
  return useQuery({
    queryKey: ["bots", teamId, channelId],
    queryFn: () => readEvery<Bot>((c) => listBots(teamId, channelId, c)),
  });
}
