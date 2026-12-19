import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { Clock, Plus } from "lucide-react";
import { useState } from "react";

import { useTeamChannels, useWaitingByChannel } from "@/api/channels";
import { usePermissions } from "@/api/permissions";
import { useCurrentTeam } from "@/api/session";
import type { ListedChannel } from "@/api/types";
import { ConnectSheet } from "@/components/channels/connect-sheet";
import { ChannelStateWord, PlatformIcon } from "@/components/channels/platform";
import { Time } from "@/components/facts";
import { RefreshFailed, Settled } from "@/components/query-state";
import { ReadOnlyNote } from "@/components/registry-bits";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { EmptyState, PageHeader } from "@/components/ui-bits";
import { CUSTOM, DASHBOARD, isQuiet, PLATFORMS, type Provider, providerName } from "@/lib/channels";
import { count } from "@/lib/runs";
import { cn } from "@/lib/utils";

type ChannelsSearch = { platform?: Provider | undefined };

/** The platform filter in the address; anything else is no filter. */
export function channelsSearch(search: Record<string, unknown>): ChannelsSearch {
  return { platform: PLATFORMS.find((p) => p === search.platform) };
}

export const Route = createFileRoute("/ui/channels/")({
  validateSearch: channelsSearch,
  component: Channels,
});

const WRITE = "channel:write";
const READ_ALL = "session:read_all";

function Channels() {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const search = Route.useSearch();
  const setSearch = Route.useNavigate();
  const { teamId } = useCurrentTeam();
  const perms = usePermissions(teamId);
  const canWrite = perms.can(WRITE);
  const readsAll = perms.can(READ_ALL);
  const [adding, setAdding] = useState(false);

  const channels = useTeamChannels(teamId);
  const waiting = useWaitingByChannel(teamId, perms.can("channel:read"));
  const all = channels.data?.items ?? [];
  const rows = search.platform ? all.filter((c) => c.provider === search.platform) : all;
  // The brain counts only the sessions this person may open, so only someone
  // who reads every conversation can call a channel quiet.
  const quiet = channels.data && readsAll ? all.filter(isQuiet).length : 0;
  const platforms = PLATFORMS.filter((p) => all.some((c) => c.provider === p));
  const clear = () => void setSearch({ search: {}, replace: true });
  const open = (c: ListedChannel) =>
    void navigate({ to: "/ui/channels/$channelId", params: { channelId: c.id } });

  return (
    <div className="space-y-5">
      <PageHeader
        title="Channels"
        finding={quiet > 0 ? `${count(quiet, "channel")} had no message in the last day.` : null}
        description="Where messages reach the team. A channel is an account on a platform: a Slack workspace, a Telegram account, a WhatsApp number, your own webhook, the dashboard. Its bots each speak for one agent."
        actions={
          canWrite ? (
            <Button size="sm" onClick={() => setAdding(true)}>
              <Plus aria-hidden />
              Connect a channel
            </Button>
          ) : null
        }
      />

      {teamId && !perms.isPending && !canWrite ? (
        <ReadOnlyNote permission={WRITE} what="channels" />
      ) : null}

      {!teamId ? (
        <EmptyState title="No team" body="Join or create a team to see its channels." />
      ) : (
        <div className="space-y-3">
          <Settled query={channels} what="the channels" loading="Loading channels">
            {(data) =>
              data.items.length === 0 ? (
                <EmptyState
                  title="No channels yet"
                  body="A channel is an account your agents talk through: a Slack workspace, a Telegram bot, a WhatsApp number, or your own webhook. Each bot in it speaks for one agent."
                />
              ) : (
                <>
                  <RefreshFailed query={waiting} what="who waits on each channel" />

                  {/* One platform needs no filter, unless the address holds one to clear. */}
                  {platforms.length > 1 || search.platform ? (
                    <fieldset className="flex flex-wrap gap-2">
                      <legend className="sr-only">Platform</legend>
                      <PlatformChip
                        label={`All ${all.length}`}
                        on={!search.platform}
                        onClick={clear}
                      />
                      {platforms.map((p) => (
                        <PlatformChip
                          key={p}
                          label={`${providerName(p)} ${all.filter((c) => c.provider === p).length}`}
                          on={search.platform === p}
                          onClick={() => void setSearch({ search: { platform: p }, replace: true })}
                        />
                      ))}
                    </fieldset>
                  ) : null}
                  {rows.length === 0 ? (
                    <EmptyState
                      title={`No ${providerName(search.platform ?? "")} channels`}
                      body="None of the team's channels is on this platform."
                      action={
                        <Button size="sm" variant="outline" onClick={clear}>
                          Show all channels
                        </Button>
                      }
                    />
                  ) : (
                    <Table stack="md" aria-label="Channels in this team">
                      <TableHeader>
                        <tr>
                          <TableHead>Channel</TableHead>
                          <TableHead>Bots</TableHead>
                          <TableHead className="text-right">Waiting</TableHead>
                          <TableHead>Last message</TableHead>
                          {readsAll ? <TableHead>State</TableHead> : null}
                        </tr>
                      </TableHeader>
                      <TableBody>
                        {rows.map((c) => (
                          <TableRow key={c.id} onOpen={() => open(c)}>
                            <TableCell className="sm:max-w-0 sm:w-2/5 stacked:w-auto stacked:max-w-none">
                              <span className="flex min-w-0 items-center gap-2.5">
                                <PlatformIcon provider={c.provider} />
                                <span className="min-w-0">
                                  <Link
                                    to="/ui/channels/$channelId"
                                    params={{ channelId: c.id }}
                                    tabIndex={-1}
                                    className="block truncate font-medium hover:underline"
                                  >
                                    {c.name}
                                  </Link>
                                  <span className="block truncate text-xs text-muted-foreground">
                                    {providerName(c.provider)}
                                  </span>
                                </span>
                              </span>
                            </TableCell>
                            <TableCell label="Bots">
                              <BotAgents channel={c} />
                            </TableCell>
                            <TableCell label="Waiting" className="text-right tabular-nums">
                              <WaitingCount
                                n={waiting.data?.by.get(c.id)}
                                more={waiting.data?.more ?? false}
                                known={waiting.data !== undefined}
                                channel={c}
                              />
                            </TableCell>
                            <TableCell
                              label="Last message"
                              className="whitespace-nowrap text-muted-foreground"
                            >
                              {c.last_message_at ? (
                                <Time iso={c.last_message_at} />
                              ) : readsAll ? (
                                "Never"
                              ) : (
                                // The brain counts only the sessions this reader may open.
                                "—"
                              )}
                            </TableCell>
                            {readsAll ? (
                              <TableCell label="State">
                                <ChannelStateWord channel={c} readsAll />
                              </TableCell>
                            ) : null}
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  )}
                  {data.more ? (
                    <p role="note" className="text-xs text-muted-foreground">
                      Showing the first {all.length} channels: the team has more than this page
                      reads.
                    </p>
                  ) : null}
                </>
              )
            }
          </Settled>
        </div>
      )}

      {teamId && canWrite ? (
        <ConnectSheet
          teamId={teamId}
          open={adding}
          onClose={() => setAdding(false)}
          onCreated={() => void qc.invalidateQueries({ queryKey: ["channels", teamId] })}
          onOpenChannel={(id) => {
            setAdding(false);
            void navigate({ to: "/ui/channels/$channelId", params: { channelId: id } });
          }}
        />
      ) : null}
    </div>
  );
}

function PlatformChip({ label, on, onClick }: { label: string; on: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      aria-pressed={on}
      onClick={onClick}
      className={cn(
        "inline-flex h-8 items-center rounded-full border px-3 text-xs transition-colors duration-150 focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none",
        on
          ? "border-foreground bg-foreground text-background"
          : "border-border-strong hover:bg-foreground/6",
      )}
    >
      {label}
    </button>
  );
}

/** The agents a channel's bots speak for: three, then how many more. */
function BotAgents({ channel }: { channel: ListedChannel }) {
  if (channel.provider === DASHBOARD)
    return <span className="text-xs text-muted-foreground">Picked in each conversation</span>;
  if (channel.provider === CUSTOM)
    return <span className="text-xs text-muted-foreground">One agent answers; no bots</span>;
  // A brain from before bots were counted sends neither: nothing is said rather than "No bots".
  if (channel.bot_agents === undefined) {
    return channel.bot_count === undefined ? (
      <span className="text-muted-foreground">—</span>
    ) : (
      <span className="text-xs">{count(channel.bot_count, "bot")}</span>
    );
  }
  const agents = channel.bot_agents;
  const total = channel.bot_count ?? agents.length;
  if (total === 0) return <span className="text-xs text-muted-foreground">No bots</span>;
  // Counted, but no agents named: the number alone.
  if (agents.length === 0) return <span className="text-xs">{count(total, "bot")}</span>;
  const more = total - agents.length;
  return (
    <span className="flex flex-wrap items-center gap-1">
      {agents.map((a, i) => (
        <span
          // Two agents may share a name, and the list is the brain's own order.
          // biome-ignore lint/suspicious/noArrayIndexKey: names are not unique, and the order is fixed
          key={i}
          title={a}
          // Below md the row is stacked and wide enough to show the whole
          // name, as a title is never seen without a pointer.
          className="max-w-full truncate rounded-full bg-card px-2 py-0.5 text-xs md:max-w-[14ch]"
        >
          {a}
        </span>
      ))}
      {more > 0 ? <span className="text-xs text-muted-foreground">+{more}</span> : null}
    </span>
  );
}

/**
 * How many wait on a channel, linked to them; nothing for a reader who may
 * not see the queue. Past the queue's first page a count is a floor, said
 * with a plus.
 */
function WaitingCount({
  n,
  more,
  known,
  channel,
}: {
  n: number | undefined;
  more: boolean;
  known: boolean;
  channel: ListedChannel;
}) {
  if (!known) return <span className="text-muted-foreground">—</span>;
  if (!n) return <span className="text-muted-foreground">{more ? "0+" : "0"}</span>;
  return (
    <Link
      to="/ui/channels/$channelId"
      params={{ channelId: channel.id }}
      search={{ tab: "people" }}
      aria-label={`${more ? "At least " : ""}${count(n, "person", "people")} waiting on ${channel.name}`}
      className="inline-flex items-center gap-1 font-medium text-waiting underline underline-offset-4"
    >
      <Clock aria-hidden className="size-3.5" />
      {more ? `${n}+` : n}
    </Link>
  );
}
