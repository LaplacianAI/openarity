import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { useState } from "react";

import { useTeamChannels } from "@/api/channels";
import { usePermissions } from "@/api/permissions";
import { useCurrentTeam } from "@/api/session";
import type { Bot, ListedChannel } from "@/api/types";
import { BotSheet } from "@/components/channels/bot-sheet";
import { BotsTab, useBots } from "@/components/channels/bots-tab";
import { ChatsTab } from "@/components/channels/chats-tab";
import { PeopleTab } from "@/components/channels/people-tab";
import { ChannelStateWord, PlatformIcon } from "@/components/channels/platform";
import { SettingsTab } from "@/components/channels/settings-tab";
import { Time } from "@/components/facts";
import { ReadOnlyNote } from "@/components/registry-bits";
import { ErrorState } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { EmptyState } from "@/components/ui-bits";
import { hasBots, providerName } from "@/lib/channels";
import { count } from "@/lib/runs";

const TABS = ["bots", "people", "chats", "settings"] as const;
type Tab = (typeof TABS)[number];

type ChannelSearch = { tab?: Tab | undefined };

/** The tab in the address, or undefined for one this page does not have. */
export function channelSearch(search: Record<string, unknown>): ChannelSearch {
  const tab = TABS.find((t) => t === search.tab);
  return { tab };
}

export const Route = createFileRoute("/ui/channels/$channelId")({
  validateSearch: channelSearch,
  component: ChannelPage,
});

const WRITE = "channel:write";

/** The tabs a channel has, in order: bots first where it has them. */
function tabsOf(provider: string): Tab[] {
  return hasBots(provider)
    ? ["bots", "people", "chats", "settings"]
    : ["settings", "chats", "people"];
}

const TAB_WORDS: Record<Tab, string> = {
  bots: "Bots",
  people: "People",
  chats: "Chats",
  settings: "Settings",
};

/** The sheet open on the page: adding a bot, or one bot's edit; n remounts it fresh each time. */
type Editing = { bot: Bot | null; token: boolean; n: number };

function ChannelPage() {
  const { channelId } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const { teamId } = useCurrentTeam();
  const perms = usePermissions(teamId);
  const canWrite = perms.can(WRITE);
  const qc = useQueryClient();
  const channels = useTeamChannels(teamId);
  const [editing, setEditing] = useState<Editing | null>(null);
  const [opens, setOpens] = useState(0);

  const channel = channels.data?.find((c) => c.id === channelId) ?? null;
  const changed = () => void qc.invalidateQueries({ queryKey: ["channels", teamId] });

  if (!teamId) {
    return <EmptyState title="No team" body="Join or create a team to see its channels." />;
  }
  if (channels.isPending) {
    return (
      <div className="space-y-3" role="status" aria-label="Loading the channel">
        <Skeleton className="h-8 w-64" />
        <Skeleton className="h-10 w-full" />
        <Skeleton className="h-10 w-full" />
      </div>
    );
  }
  if (channels.isError) {
    return (
      <ErrorState
        what="the channel"
        error={channels.error}
        onRetry={() => channels.refetch()}
        retrying={channels.isRefetching}
      />
    );
  }
  if (!channel) {
    return (
      <div className="space-y-4">
        <Crumb name="Not found" />
        <EmptyState
          title="This channel isn't in the team"
          body="It was disconnected, or the link is to another team's channel."
        />
        <Button asChild variant="outline">
          <Link to="/ui/channels">All channels</Link>
        </Button>
      </div>
    );
  }

  const tabs = tabsOf(channel.provider);
  const tab = search.tab && tabs.includes(search.tab) ? search.tab : tabs[0];
  const bots = hasBots(channel.provider);
  const open = (bot: Bot | null, token: boolean) => {
    setOpens((n) => n + 1);
    setEditing({ bot, token, n: opens + 1 });
  };

  return (
    <div className="space-y-5">
      <header className="space-y-1">
        <Crumb name={channel.name} />
        <div className="flex flex-wrap items-center gap-3">
          <PlatformIcon provider={channel.provider} />
          <h1 className="min-w-0 truncate text-xl font-semibold tracking-tight">{channel.name}</h1>
          <ChannelStateWord channel={channel} readsAll={perms.can("session:read_all")} />
          <span className="flex-1" />
          {bots && canWrite ? (
            <Button size="sm" onClick={() => open(null, false)}>
              <Plus aria-hidden />
              Add a bot
            </Button>
          ) : null}
        </div>
        <p className="text-xs text-muted-foreground">
          {providerName(channel.provider)}
          {bots ? ` · ${count(channel.bot_count ?? 0, "bot")}` : ""} ·{" "}
          {channel.last_message_at ? (
            <>
              last message <Time iso={channel.last_message_at} />
            </>
          ) : (
            "no messages yet"
          )}
        </p>
      </header>

      {!perms.isPending && !canWrite ? <ReadOnlyNote permission={WRITE} what="channels" /> : null}

      <Tabs
        value={tab}
        onValueChange={(v) =>
          void navigate({
            search: { tab: TABS.find((t) => t === v) },
            replace: true,
          })
        }
      >
        <TabsList aria-label={`${channel.name}'s pages`}>
          {tabs.map((t) => (
            <TabsTrigger key={t} value={t}>
              {TAB_WORDS[t]}
              {t === "bots" && channel.bot_count !== undefined ? (
                <span className="text-xs font-normal text-muted-foreground tabular-nums">
                  {channel.bot_count}
                </span>
              ) : null}
            </TabsTrigger>
          ))}
        </TabsList>
        {bots ? (
          <TabsContent value="bots">
            <BotsTab
              teamId={teamId}
              channel={channel}
              canWrite={canWrite}
              onEdit={(b, token) => open(b, token)}
            />
          </TabsContent>
        ) : null}
        <TabsContent value="people">
          <PeopleTab
            teamId={teamId}
            channel={channel}
            canRead={perms.can("channel:read")}
            canApprove={perms.can("sender:approve")}
            canManage={perms.can("membership:write")}
          />
        </TabsContent>
        <TabsContent value="chats">
          <ChatsTab teamId={teamId} channel={channel} />
        </TabsContent>
        <TabsContent value="settings">
          <SettingsTab
            teamId={teamId}
            channel={channel}
            canWrite={canWrite}
            onChanged={changed}
            onDeleted={() => {
              changed();
              void navigate({ to: "/ui/channels" });
            }}
          />
        </TabsContent>
      </Tabs>

      {bots && canWrite ? (
        <EditSheet
          teamId={teamId}
          channel={channel}
          editing={editing}
          onClose={() => setEditing(null)}
        />
      ) : null}
    </div>
  );
}

/** The bot sheet, with the channel's bots for its word and agent checks. */
function EditSheet({
  teamId,
  channel,
  editing,
  onClose,
}: {
  teamId: string;
  channel: ListedChannel;
  editing: Editing | null;
  onClose: () => void;
}) {
  const bots = useBots(teamId, channel.id);
  // Kept while it closes, so the sheet slides out with what it showed.
  const [last, setLast] = useState<Editing | null>(editing);
  if (editing && editing !== last) setLast(editing);
  const shown = editing ?? last;
  return (
    <BotSheet
      key={shown?.n ?? 0}
      teamId={teamId}
      channel={channel}
      bots={bots.data ?? []}
      bot={shown?.bot ?? null}
      tokenFirst={shown?.token ?? false}
      open={editing !== null}
      onClose={onClose}
    />
  );
}

function Crumb({ name }: { name: string }) {
  return (
    <nav aria-label="Breadcrumb" className="text-xs text-muted-foreground">
      <Link to="/ui/channels" className="hover:text-foreground hover:underline">
        Channels
      </Link>{" "}
      / <span aria-current="page">{name}</span>
    </nav>
  );
}
