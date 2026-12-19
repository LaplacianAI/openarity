/**
 * Who wrote and waits to be let in, oldest first: on one channel, or on
 * every channel of the team with where each wrote. Letting them in is on
 * Sender approvals, which the row links to.
 */
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Clock } from "lucide-react";

import { listPendingSenders, listTeamPendingSenders } from "@/api";
import { pendingKey } from "@/api/channels";
import { nextCursorOf } from "@/api/client";
import type { ListedChannel, Page, TeamPendingSender } from "@/api/types";
import { ChannelChip } from "@/components/channels/channel-chip";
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
    queryKey: pendingKey(teamId, channel ? channel.id : "team"),
    // One channel's queue is read as the team's is, each row saying where it
    // wrote, so the rows below have one shape whichever was asked.
    queryFn: ({ pageParam }): Promise<Page<TeamPendingSender>> =>
      channel
        ? listPendingSenders(teamId, channel.id, pageParam).then((page) => ({
            ...page,
            items: page.items.map((p) => ({
              ...p,
              channel_id: channel.id,
              channel_name: channel.name,
              channel_provider: channel.provider,
            })),
          }))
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
                    <TableRow key={`${p.channel_id}:${p.sender_ref}`}>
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
                            id={p.channel_id}
                            name={p.channel_name}
                            provider={p.channel_provider}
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
