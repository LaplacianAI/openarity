/**
 * The people of one channel: who wrote and waits to be let in, oldest first,
 * then who is let in and as whom. Both are what the team's Sender approvals
 * show, this channel's alone.
 */
import { useTeamMembers } from "@/api/members";
import { CHANNEL_READ } from "@/api/permissions";
import type { ListedChannel } from "@/api/types";
import { OnChannel } from "@/components/let-in";
import { RefreshFailed } from "@/components/query-state";
import { ForbiddenState } from "@/components/states";
import { WaitingQueue } from "@/components/waiting-queue";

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
  // Who each sender is bound to: the page doesn't wait for it, and says if it fails.
  const { read: membersRead, members } = useTeamMembers(teamId, { when: canRead });
  if (!canRead) {
    return <ForbiddenState what="who waits and who is let in" permission={CHANNEL_READ} />;
  }
  return (
    <div className="space-y-8">
      <RefreshFailed query={membersRead} what="the team's members, who senders speak as" />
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
