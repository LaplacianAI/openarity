import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";

import { useMyDeviceChannels, useTeamChannels } from "@/api/channels";
import { useLinkedTeam } from "@/api/linked-team";
import { CHANNEL_WRITE, usePermissions } from "@/api/permissions";
import { useCurrentTeam, useMemberTeams, useTeamOutsideList } from "@/api/session";
import { EntryFrame } from "@/components/entry-frame";
import { Reading } from "@/components/link/parts";
import { TurnOn } from "@/components/link/turn-on";
import { Button } from "@/components/ui/button";
import { DEVICE } from "@/lib/channels";

/** The link a member copied for their admin: turning the app on for that team, with no computer to link. */
export function FromAMember({ id, notYou }: { id: string; notYou: ReactNode }) {
  // It becomes the team that is open, as this page leads to one about its channel.
  const linked = useLinkedTeam(id, () => {});
  const open = linked.status === "open";
  const listed = useCurrentTeam().teams.find((t) => t.id === id);
  const outside = useTeamOutsideList(id, open && !listed);
  const team = listed ?? outside.probe.data;
  const perms = usePermissions(open ? id : null);

  // A super admin may not be in it, and their own teams' channels say nothing of it.
  const member = useMemberTeams();
  const joined = member.data?.some((t) => t.id === id);
  const own = useMyDeviceChannels();
  const all = useTeamChannels(id, open && joined === false);
  const [turnedOn, setTurnedOn] = useState<string | null>(null);
  const has =
    turnedOn ??
    (joined
      ? own.data?.items.find((c) => c.team.id === id)?.id
      : all.data?.items.find((c) => c.provider === DEVICE)?.id);

  const reading = { title: "Turn the app on", why: "For the whole team.", notYou };
  if (linked.status === "elsewhere") {
    return (
      <EntryFrame
        title="This team isn't one of yours"
        why="It was deleted, or you are signed in as someone who isn't in it."
      >
        {notYou}
      </EntryFrame>
    );
  }
  if (linked.status === "failed") {
    const read = { isError: true, isFetching: false, error: linked.error, refetch: linked.retry };
    return <Reading {...reading} what={linked.what} read={read} />;
  }
  const channels = joined === false ? all : own;
  for (const read of [member, channels]) {
    if (read.data === undefined) return <Reading {...reading} what="the team's app" read={read} />;
  }
  if (!team || !open || perms.isPending) {
    return <Reading {...reading} what="the team" read={outside.probe} />;
  }
  if (!has) {
    return (
      <TurnOn
        team={team}
        title={`Turn the app on for ${team.name}`}
        otherwise=""
        onTurnedOn={setTurnedOn}
        notYou={notYou}
      />
    );
  }
  return (
    <EntryFrame
      arrived={turnedOn !== null}
      title={`The app is on for ${team.name}`}
      why={
        joined
          ? "Everyone in the team can press Connect in the app now, and link their own computer."
          : "Its members can press Connect in the app now, and link their own computer. You aren't one of them, so you can't link yours to it."
      }
    >
      <div className="space-y-5">
        {perms.can(CHANNEL_WRITE) ? (
          <Button asChild className="w-full">
            <Link to="/ui/channels/$channelId" params={{ channelId: has }}>
              Give it more agents to call
            </Link>
          </Button>
        ) : (
          <p role="note" className="text-sm text-muted-foreground">
            Giving it more agents to call needs{" "}
            <span className="font-mono text-xs">{CHANNEL_WRITE}</span>: ask an admin of the team.
          </p>
        )}
        {notYou}
      </div>
    </EntryFrame>
  );
}
