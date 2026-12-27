import { type InfiniteData, type QueryClient, useQuery } from "@tanstack/react-query";

import { listBots, listChannels, listMyDeviceChannels, listTeamPendingSenders } from "@/api";
import type { Bot, KnownLine, ListedChannel, Page } from "@/api/types";

/** The most pages read for one whole list: far past any team's channels or a channel's bots. */
export const MAX_PAGES = 20;

/** A whole list, and whether pages were left unread past the limit. */
export type Every<T> = { items: T[]; more: boolean };

/** Reads a list page by page, up to the limit, saying whether any was left. */
export async function readEvery<T>(
  page: (cursor: string | null) => Promise<Page<T>>,
): Promise<Every<T>> {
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

/** Where every channel of a team is kept; under ["channels", teamId], which a change invalidates. */
export function teamChannelsKey(teamId: string | null) {
  return ["channels", teamId, "every"] as const;
}

/**
 * Where a team's people are kept, every filter of the list under it: a change
 * to who is in the team, or to their accounts, invalidates this.
 */
export function peopleKey(teamId: string | null) {
  return ["people", teamId] as const;
}

/**
 * Where what agents know of a team's people is kept, everyone's: a change to a
 * line is read again wherever it shows.
 */
export function knownKey(teamId: string) {
  return ["known", teamId] as const;
}

/** Where a save of one line is told of while it is on its way, by the id the line was first read with. */
export function savingKey(teamId: string, line: string | null) {
  return ["known-save", teamId, line] as const;
}

/**
 * Takes a line out of every list of them read, at once: a page read on top of
 * those before, as "Load more" does, would otherwise have it still listed, as
 * brought back.
 */
export function dropKnownLine(qc: QueryClient, teamId: string, id: string) {
  qc.setQueriesData<InfiniteData<Page<KnownLine>>>(
    { queryKey: knownKey(teamId) },
    (held) =>
      held && {
        ...held,
        pages: held.pages.map((p) => ({ ...p, items: p.items.filter((l) => l.id !== id) })),
      },
  );
}

/**
 * Where who waits to be let in is kept: every queue of the team under
 * ["pending", teamId], each read (one channel's, the team's, Home's count)
 * under its own scope. Letting someone in, or renaming a channel the rows
 * name, invalidates the lot.
 */
export function pendingKey(teamId: string | null, scope?: string) {
  return scope === undefined
    ? (["pending", teamId] as const)
    : (["pending", teamId, scope] as const);
}

/** Where every bot of a channel is kept. */
export function botsKey(teamId: string, channelId: string) {
  return ["bots", teamId, channelId] as const;
}

/**
 * Every channel of the team. The brain lists channels but has no read of
 * one, so a page about one channel reads the team's list, which a team keeps
 * to a handful, and finds it there; every screen that needs the whole list
 * shares this one key and shape.
 */
export function useTeamChannels(teamId: string | null, enabled = true) {
  return useQuery({
    queryKey: teamChannelsKey(teamId),
    queryFn: () => readEvery<ListedChannel>((c) => listChannels(teamId as string, c)),
    enabled: Boolean(teamId) && enabled,
  });
}

/** Where the app's channels of the reader's own teams are kept. */
export const MY_DEVICE_CHANNELS = ["device-channels"] as const;

/** Which of the teams the reader is a member of have the app, and whom they may call on each. */
export function useMyDeviceChannels() {
  return useQuery({
    queryKey: MY_DEVICE_CHANNELS,
    queryFn: ({ signal }) => listMyDeviceChannels(signal),
  });
}

/** Every bot of a channel: one to a few dozen, all shown; read only while enabled. */
export function useBots(teamId: string, channelId: string, enabled = true) {
  return useQuery({
    queryKey: botsKey(teamId, channelId),
    queryFn: () => readEvery<Bot>((c) => listBots(teamId, channelId, c)),
    enabled,
  });
}

/** How much of the team's one queue of waiting senders a list reads to count them. */
const WAITING_READ = 100;

/**
 * How many of the team's waiting senders wait on each channel, from the
 * first page of the team's one queue; more says the queue went past it, so
 * a count is a floor.
 */
export function useWaitingByChannel(teamId: string | null, enabled: boolean) {
  return useQuery({
    // Under ["pending", teamId], so letting someone in reads it again.
    queryKey: pendingKey(teamId, "by-channel"),
    queryFn: async () => {
      const page = await listTeamPendingSenders(teamId as string, null, WAITING_READ);
      const by = new Map<string, number>();
      for (const p of page.items) by.set(p.channel_id, (by.get(p.channel_id) ?? 0) + 1);
      return { by, more: Boolean(page.next_cursor) };
    },
    enabled: Boolean(teamId) && enabled,
  });
}
