/**
 * The people of one channel: who wrote and waits to be let in, oldest first,
 * then who is let in and as whom. Both are what the team's Sender approvals
 * show, this channel's alone.
 */
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Clock } from "lucide-react";

import { listMembers, listPendingSenders } from "@/api";
import { nextCursorOf } from "@/api/client";
import type { ListedChannel } from "@/api/types";
import { Time } from "@/components/facts";
import { membersOf, OnChannel } from "@/components/let-in";
import { RefreshFailed, Settled } from "@/components/query-state";
import { ForbiddenState } from "@/components/states";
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

/** Who wrote on this channel and waits, oldest first; letting them in is on Sender approvals. */
function WaitingQueue({
  teamId,
  channel,
  canApprove,
}: {
  teamId: string;
  channel: ListedChannel;
  canApprove: boolean;
}) {
  const queue = useInfiniteQuery({
    queryKey: ["pending", teamId, channel.id],
    queryFn: ({ pageParam }) => listPendingSenders(teamId, channel.id, pageParam),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
  });
  const id = `waiting-${channel.id}`;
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
        what={`who waits on ${channel.name}`}
        loading={`Loading who waits on ${channel.name}`}
        rows={1}
      >
        {(data) => {
          const all = data.pages.flatMap((p) => p.items);
          return all.length === 0 ? (
            <p className="text-sm text-muted-foreground">Nobody is waiting on this channel.</p>
          ) : (
            <>
              <Table aria-label={`Waiting on ${channel.name}`}>
                <TableHeader>
                  <tr>
                    <TableHead>Who wrote</TableHead>
                    <TableHead>First wrote</TableHead>
                    <TableHead className="text-right">Messages</TableHead>
                    <TableHead>
                      <span className="sr-only">Let in</span>
                    </TableHead>
                  </tr>
                </TableHeader>
                <TableBody>
                  {all.map((p) => (
                    <TableRow key={p.sender_ref}>
                      <TableCell>
                        {/* A name a stranger chose: text, as it came. */}
                        <span className="block font-medium">
                          {p.sender_name || "No name given"}
                        </span>
                        <Mono className="block truncate">{p.sender_ref}</Mono>
                      </TableCell>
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

export function PeopleTab({
  teamId,
  channel,
  canRead,
  canApprove,
  canManage,
}: {
  teamId: string;
  channel: ListedChannel;
  /** channel:read: what strangers chose to be called, and their accounts. */
  canRead: boolean;
  canApprove: boolean;
  canManage: boolean;
}) {
  // Every member may read the team's members, so who each sender is bound to is known.
  const members = useQuery({
    queryKey: ["members", teamId],
    queryFn: () => listMembers(teamId),
    enabled: canRead,
  });
  if (!canRead) {
    return <ForbiddenState what="who waits and who is let in" permission="channel:read" />;
  }
  return (
    <div className="space-y-8">
      <RefreshFailed query={members} what="the team's members, who senders speak as" />
      <WaitingQueue teamId={teamId} channel={channel} canApprove={canApprove} />
      <div className="space-y-3">
        <h2 className="text-base font-medium">Let in</h2>
        <OnChannel
          teamId={teamId}
          channel={channel}
          members={membersOf(members)}
          canRemove={canApprove}
          canManage={canManage}
          heading={false}
        />
      </div>
    </div>
  );
}
