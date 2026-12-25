import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { useState } from "react";

import { type Every, teamChannelsKey, useTeamChannels } from "@/api/channels";
import { CHANNEL_READ, CHANNEL_WRITE, usePermissions } from "@/api/permissions";
import { useCurrentTeam } from "@/api/session";
import type { Bot, ListedChannel } from "@/api/types";
import { BotSheet } from "@/components/channels/bot-sheet";
import { BotsTab } from "@/components/channels/bots-tab";
import { ChatsTab } from "@/components/channels/chats-tab";
import { PeopleTab } from "@/components/channels/people-tab";
import { ChannelStateWord, PlatformIcon } from "@/components/channels/platform";
import { SettingsTab } from "@/components/channels/settings-tab";
import { Time } from "@/components/facts";
import { type Read, RefreshFailed, Unsettled } from "@/components/query-state";
import { ReadOnlyNote } from "@/components/registry-bits";
import { Button } from "@/components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { EmptyState } from "@/components/ui-bits";
import { hasBots, onlyMembers, providerName } from "@/lib/channels";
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

/**
 * The tabs a channel has, in order: bots first where it has them. A channel
 * without bots opens on its settings, which hold what answers it. The
 * dashboard's and the app's have no People: who writes there is a member who
 * signed in, never a sender someone lets in.
 */
export function tabsOf(provider: string): Tab[] {
  const tabs: Tab[] = hasBots(provider)
    ? ["bots", "people", "chats", "settings"]
    : ["settings", "chats", "people"];
  return onlyMembers(provider) ? tabs.filter((t) => t !== "people") : tabs;
}

const TAB_WORDS: Record<Tab, string> = {
  bots: "Bots",
  people: "People",
  chats: "Chats",
  settings: "Settings",
};

/**
 * The sheet on the page: adding a bot (bot null), or one bot's edit, maybe on
 * its token. Kept once it closes, so the sheet still shows its bot as it
 * slides shut.
 */
type Editing = { bot: Bot | null; token: boolean; open: boolean };

function ChannelPage() {
  const { channelId } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const { teamId } = useCurrentTeam();
  const perms = usePermissions(teamId);
  const canWrite = perms.can(CHANNEL_WRITE);
  const qc = useQueryClient();
  const channels = useTeamChannels(teamId);
  const [editing, setEditing] = useState<Editing | null>(null);
  const readsAll = perms.can("session:read_all");

  // The channel being disconnected stays shown while the page leaves for the
  // list, which has dropped it already: neither says it is missing.
  const [leaving, setLeaving] = useState<ListedChannel | null>(null);
  const channel =
    channels.data?.items.find((c) => c.id === channelId) ??
    (leaving?.id === channelId ? leaving : null);
  const changed = () => void qc.invalidateQueries({ queryKey: ["channels", teamId] });

  if (!teamId) {
    return <EmptyState title="No team" body="Join or create a team to see its channels." />;
  }
  // Only a read never had: a failed refetch keeps what was read, and an open sheet with it.
  if (channels.data === undefined) {
    return <Unsettled query={channels} what="the channel" loading="Loading the channel" rows={3} />;
  }
  if (!channel) {
    return (
      <div className="space-y-4">
        <Crumb name="Not found" />
        <ChannelsStale channels={channels} />
        <EmptyState
          title="This channel isn't in the team"
          body={
            channels.data.more
              ? "The team has more channels than the dashboard reads, and this one is past them, so it can't be shown here."
              : "It was disconnected, or the link is to another team's channel."
          }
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
  const open = (bot: Bot | null, token: boolean) => setEditing({ bot, token, open: true });
  // Disconnected, and on its way to the list: nothing on it can be used.
  const gone = leaving?.id === channel.id;

  return (
    <div className="space-y-5">
      <header className="space-y-1">
        <Crumb name={channel.name} />
        <div className="flex flex-wrap items-center gap-3">
          <PlatformIcon provider={channel.provider} />
          <h1
            title={channel.name}
            className="min-w-0 truncate text-xl font-semibold tracking-tight"
          >
            {channel.name}
          </h1>
          <ChannelStateWord channel={channel} readsAll={readsAll} />
          <span className="flex-1" />
          {bots && canWrite && !gone ? (
            <Button size="sm" onClick={() => open(null, false)}>
              <Plus aria-hidden />
              Add a bot
            </Button>
          ) : null}
        </div>
        <p className="text-xs text-muted-foreground">
          {providerName(channel.provider)}
          {bots && channel.bot_count !== undefined ? ` · ${count(channel.bot_count, "bot")}` : ""}
          {channel.last_message_at ? (
            <>
              {" "}
              · last message <Time iso={channel.last_message_at} />
            </>
          ) : readsAll ? (
            " · no messages yet"
          ) : null}
        </p>
      </header>

      {gone ? (
        <p role="status" className="text-sm text-muted-foreground">
          Disconnected {channel.name}. Opening{" "}
          <Link to="/ui/channels" className="underline underline-offset-2 hover:text-foreground">
            the team's channels
          </Link>
          …
        </p>
      ) : (
        <>
          {!perms.isPending && !canWrite ? (
            <ReadOnlyNote permission={CHANNEL_WRITE} what="channels" />
          ) : null}
          <ChannelsStale channels={channels} />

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
                    <>
                      {/* A space, so the tab is read "Bots 2", not "Bots2". */}{" "}
                      <span className="text-xs font-normal text-muted-foreground tabular-nums">
                        {channel.bot_count}
                      </span>
                    </>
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
                canRead={perms.can(CHANNEL_READ)}
                canApprove={perms.can("sender:approve")}
                canManage={perms.can("membership:write")}
                canChange={canWrite}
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
                  // The list drops it at once, so it is never offered again while
                  // the list is read again; this page keeps showing it as it leaves.
                  setLeaving(channel);
                  qc.setQueryData<Every<ListedChannel>>(teamChannelsKey(teamId), (old) =>
                    old ? { ...old, items: old.items.filter((c) => c.id !== channel.id) } : old,
                  );
                  // Read again however the move ends: the list is the brain's to
                  // say. A move that fails is swallowed on purpose: the page stays
                  // on its leaving line, whose link to the list is the way on, and
                  // there is nothing more to tell than that line already says.
                  void navigate({ to: "/ui/channels" })
                    .finally(changed)
                    .catch(() => {});
                }}
              />
            </TabsContent>
          </Tabs>

          {bots && canWrite ? (
            <BotSheet
              teamId={teamId}
              channel={channel}
              bot={editing?.bot ?? null}
              tokenFirst={editing?.token ?? false}
              open={editing?.open ?? false}
              onClose={() => setEditing((e) => (e ? { ...e, open: false } : e))}
            />
          ) : null}
        </>
      )}
    </div>
  );
}

/** The team's channels couldn't be read again: what the page shows may be out of date. */
function ChannelsStale({ channels }: { channels: Read }) {
  return <RefreshFailed query={channels} what="the team's channels" />;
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
