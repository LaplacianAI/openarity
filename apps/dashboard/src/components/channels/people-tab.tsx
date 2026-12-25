/**
 * The people of one channel: who wrote and waits to be let in, oldest first,
 * then who is let in and as whom. Both are what the team's Sender approvals
 * show, this channel's alone. Above them, what its platform will not tell its
 * bots, for those who can change that.
 */
import { ExternalLink, TriangleAlert } from "lucide-react";

import { useBots } from "@/api/channels";
import { useTeamMembers } from "@/api/members";
import { CHANNEL_READ } from "@/api/permissions";
import type { ListedChannel } from "@/api/types";
import { OnChannel } from "@/components/let-in";
import { RefreshFailed } from "@/components/query-state";
import { ForbiddenState } from "@/components/states";
import { Button } from "@/components/ui/button";
import { WaitingQueue } from "@/components/waiting-queue";
import { SLACK } from "@/lib/channels";
import { notSaid } from "@/lib/people";

export function PeopleTab({
  teamId,
  channel,
  canRead,
  canApprove,
  canManage,
  canChange,
}: {
  teamId: string;
  channel: ListedChannel;
  /** channel:read: what strangers chose to be called, and their accounts. */
  canRead: boolean;
  canApprove: boolean;
  canManage: boolean;
  /** channel:write: what a bot's app lacks is theirs to fix. */
  canChange: boolean;
}) {
  // Who each sender is bound to: the page doesn't wait for it, and says if it fails.
  const { read: membersRead, members } = useTeamMembers(teamId, { when: canRead });
  if (!canRead) {
    return <ForbiddenState what="who waits and who is let in" permission={CHANNEL_READ} />;
  }
  return (
    <div className="space-y-8">
      <RefreshFailed query={membersRead} what="the team's members, who senders speak as" />
      {canChange && channel.provider === SLACK ? (
        <ScopesNote teamId={teamId} channelId={channel.id} />
      ) : null}
      <WaitingQueue teamId={teamId} channel={channel} canApprove={canApprove} />
      <div className="space-y-3">
        <h2 className="text-base font-medium">Let in</h2>
        <OnChannel
          teamId={teamId}
          channel={channel}
          members={members}
          canRemove={canApprove}
          canManage={canManage}
          heading={false}
        />
      </div>
    </div>
  );
}

/**
 * Slack said no when a bot asked who is in a channel, and what its app must be
 * given. Nothing while the bots are being read, or when none lacks anything:
 * it goes away with the next read that works.
 */
function ScopesNote({ teamId, channelId }: { teamId: string; channelId: string }) {
  const bots = useBots(teamId, channelId);
  const lacking = (bots.data?.items ?? []).flatMap((b) =>
    b.missing_scopes?.length ? [{ id: b.id, name: b.name, scopes: b.missing_scopes }] : [],
  );
  if (lacking.length === 0) return null;
  return (
    <section
      aria-label="What Slack does not tell"
      className="flex gap-3 rounded-lg border border-border p-4"
    >
      <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />
      <div className="min-w-0 space-y-2 text-sm">
        <h2 className="font-medium">Agents know only the people who have written here</h2>
        <ul className="max-w-[70ch] space-y-1 text-muted-foreground">
          {lacking.map((b) => (
            <li key={b.id}>
              Slack does not let {b.name}'s app {notSaid(b.scopes)}. Under OAuth & Permissions, add{" "}
              {b.scopes.map((s, i) => (
                <span key={s}>
                  {i === 0 ? "" : i === b.scopes.length - 1 ? " and " : ", "}
                  <span className="font-mono text-xs text-foreground">{s}</span>
                </span>
              ))}{" "}
              to its bot token scopes, then install it again.
            </li>
          ))}
        </ul>
        <p className="max-w-[70ch] text-muted-foreground">
          Done already? This goes away within about an hour of an agent next being used in Slack.
        </p>
        <Button asChild variant="outline" size="sm" className="mt-1">
          <a href="https://api.slack.com/apps" target="_blank" rel="noopener noreferrer">
            Open your Slack apps
            <ExternalLink aria-hidden className="size-3.5" />
          </a>
        </Button>
      </div>
    </section>
  );
}
