/**
 * Who wrote and waits to be let in, oldest first: on one channel, or on
 * every channel of the team with where each wrote. Letting them in is on
 * Sender approvals, which the row links to.
 */
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Clock } from "lucide-react";

import { listPendingSenders, listTeamPendingSenders } from "@/api";
import { nextCursorOf } from "@/api/client";
import type { ListedChannel, Page, PendingSender, TeamPendingSender } from "@/api/types";
import { PlatformMark } from "@/components/channels/platform";
import { Time } from "@/components/facts";
import { Settled } from "@/components/query-state";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { LoadMore, Mono } from "@/components/ui-bits";

type Waiting = PendingSender &
  Partial<Pick<TeamPendingSender, "channel_id" | "channel_name" | "channel_provider">>;

/**
 * The queue of one channel when channel is given, else the team's: the same
 * read, under the same key, as Sender approvals shows.
 */
export function WaitingQueue({
  teamId,
  channel,
  canApprove,
}: {
  teamId: string;
  channel?: ListedChannel;
  canApprove: boolean;
}) {
  const queue = useInfiniteQuery({
    queryKey: ["pending", teamId, channel ? channel.id : "team"],
    queryFn: ({ pageParam }): Promise<Page<Waiting>> =>
      channel
        ? listPendingSenders(teamId, channel.id, pageParam)
        : listTeamPendingSenders(teamId, pageParam),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
  });
  const where = channel ? `on ${channel.name}` : "on the team's channels";
  const id = `waiting-${channel?.id ?? "team"}`;
  const rows = queue.data?.pages.flatMap((p) => p.items);
  return (
    <section aria-labelledby={id} className="space-y-3">
      <h2 id={id} className="flex items-center gap-2 text-base font-medium">
        <Clock aria-hidden className="size-4 text-waiting" />
        Waiting
        {rows ? ` · ${rows.length}${queue.hasNextPage ? "+" : ""}` : null}
      </h2>
      <Settled
        query={queue}
        what={`who waits ${where}`}
        loading={`Loading who waits ${where}`}
        rows={1}
      >
        {(data) => {
          const all = data.pages.flatMap((p) => p.items);
          return all.length === 0 ? (
            <p className="text-sm text-muted-foreground">
              {channel ? "Nobody is waiting on this channel." : "Nobody is waiting."}
            </p>
          ) : (
            <>
              <Table aria-label={`Waiting ${where}`}>
                <TableHeader>
                  <tr>
                    <TableHead>Who wrote</TableHead>
                    {channel ? null : <TableHead>On</TableHead>}
                    <TableHead>First wrote</TableHead>
                    <TableHead className="text-right">Messages</TableHead>
                    <TableHead>
                      <span className="sr-only">Let in</span>
                    </TableHead>
                  </tr>
                </TableHeader>
                <TableBody>
                  {all.map((p) => (
                    <TableRow key={`${p.channel_id ?? ""}:${p.sender_ref}`}>
                      <TableCell>
                        {/* A name a stranger chose: text, as it came. */}
                        <span className="block font-medium">
                          {p.sender_name || "No name given"}
                        </span>
                        <Mono className="block truncate">{p.sender_ref}</Mono>
                      </TableCell>
                      {channel ? null : (
                        <TableCell label="On">
                          <ChannelChip
                            id={p.channel_id ?? ""}
                            name={p.channel_name ?? ""}
                            provider={p.channel_provider ?? ""}
                          />
                        </TableCell>
                      )}
                      <TableCell
                        label="First wrote"
                        className="whitespace-nowrap text-muted-foreground"
                      >
                        <Time iso={p.first_seen} />
                      </TableCell>
                      <TableCell label="Messages" className="text-right tabular-nums">
                        {p.seen_count}
                      </TableCell>
                      <TableCell className="text-right">
                        {canApprove ? (
                          <Button asChild variant="outline" size="sm">
                            <Link to="/ui/approvals">Let in</Link>
                          </Button>
                        ) : null}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              <LoadMore
                hasMore={Boolean(queue.hasNextPage)}
                loading={queue.isFetchingNextPage}
                onClick={() => queue.fetchNextPage()}
                loadedLabel={`${all.length} waiting`}
              />
            </>
          );
        }}
      </Settled>
    </section>
  );
}

/** A channel by its platform's mark and name, linked to its page. */
export function ChannelChip({
  id,
  name,
  provider,
}: {
  id: string;
  name: string;
  provider: string;
}) {
  return (
    <Link
      to="/ui/channels/$channelId"
      params={{ channelId: id }}
      className="inline-flex max-w-full items-center gap-1.5 rounded-full border border-border-strong px-2 py-0.5 text-xs transition-colors duration-150 hover:bg-foreground/6 focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none"
    >
      <PlatformMark provider={provider} className="text-muted-foreground" />
      <span className="truncate">{name}</span>
    </Link>
  );
}
