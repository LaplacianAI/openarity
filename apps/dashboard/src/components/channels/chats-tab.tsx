/** A channel's conversations: the Sessions list, this channel's alone. */
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { listSessions } from "@/api";
import { nextCursorOf } from "@/api/client";
import type { ListedChannel } from "@/api/types";
import { SessionTable } from "@/components/session-table";
import { ErrorState } from "@/components/states";
import { Skeleton } from "@/components/ui/skeleton";
import { EmptyState, LoadMore } from "@/components/ui-bits";

export function ChatsTab({ teamId, channel }: { teamId: string; channel: ListedChannel }) {
  const chats = useInfiniteQuery({
    queryKey: ["sessions", teamId, { channel: channel.id }],
    queryFn: ({ pageParam }) => listSessions(teamId, pageParam, { channelId: channel.id }),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
  });
  if (chats.isPending) {
    return (
      <div className="space-y-1" role="status" aria-label="Loading chats">
        <Skeleton className="h-10 w-full" />
        <Skeleton className="h-10 w-full" />
      </div>
    );
  }
  if (chats.isError) {
    return (
      <ErrorState
        what={`the chats of ${channel.name}`}
        error={chats.error}
        onRetry={() => chats.refetch()}
        retrying={chats.isRefetching}
      />
    );
  }
  const rows = chats.data.pages.flatMap((p) => p.items);
  if (rows.length === 0) {
    return (
      <EmptyState
        title="No chats yet"
        body="A chat begins the first time someone let in writes to one of its bots. Ones you may not read are left out."
      />
    );
  }
  return (
    <div className="space-y-3">
      <SessionTable sessions={rows} label={`Chats on ${channel.name}`} channel={false} />
      <LoadMore
        hasMore={Boolean(chats.hasNextPage)}
        loading={chats.isFetchingNextPage}
        onClick={() => chats.fetchNextPage()}
        loadedLabel={`${rows.length} chat${rows.length === 1 ? "" : "s"} loaded`}
      />
      <p className="text-xs text-muted-foreground">
        Also under{" "}
        <Link
          to="/ui/sessions"
          search={{ channel: channel.id }}
          className="font-medium text-foreground underline underline-offset-4"
        >
          Sessions
        </Link>
        , filtered to this channel.
      </p>
    </div>
  );
}
