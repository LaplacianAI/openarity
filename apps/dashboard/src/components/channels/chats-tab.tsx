/** A channel's conversations: the Sessions list, this channel's alone. */
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { listSessions } from "@/api";
import { nextCursorOf } from "@/api/client";
import type { ListedChannel } from "@/api/types";
import { Settled } from "@/components/query-state";
import { SESSION_COLUMNS, SessionTable } from "@/components/session-table";
import { EmptyState, LoadMore } from "@/components/ui-bits";

/** A channel's own chats need no channel column. */
const ON_A_CHANNEL = SESSION_COLUMNS.filter((c) => c !== "channel");

export function ChatsTab({ teamId, channel }: { teamId: string; channel: ListedChannel }) {
  const chats = useInfiniteQuery({
    queryKey: ["sessions", teamId, { channel: channel.id }],
    queryFn: ({ pageParam }) => listSessions(teamId, pageParam, { channelId: channel.id }),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
  });
  return (
    <div className="space-y-3">
      <Settled query={chats} what={`the chats of ${channel.name}`} loading="Loading chats">
        {(data) => {
          const rows = data.pages.flatMap((p) => p.items);
          return rows.length === 0 ? (
            <EmptyState
              title="No chats yet"
              body="A chat begins the first time someone let in writes to one of its bots. Ones you may not read are left out."
            />
          ) : (
            <>
              <SessionTable
                sessions={rows}
                label={`Chats on ${channel.name}`}
                columns={ON_A_CHANNEL}
              />
              <LoadMore
                hasMore={Boolean(chats.hasNextPage)}
                loading={chats.isFetchingNextPage}
                onClick={() => chats.fetchNextPage()}
                loadedLabel={`${rows.length} chat${rows.length === 1 ? "" : "s"} loaded`}
              />
            </>
          );
        }}
      </Settled>
      {chats.data?.pages.some((p) => p.items.length > 0) ? (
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
      ) : null}
    </div>
  );
}
