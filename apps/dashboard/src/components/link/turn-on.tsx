/** Turning the app on for a team, or asking who may. */
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useState } from "react";

import { createChannel } from "@/api";
import { MY_DEVICE_CHANNELS } from "@/api/channels";
import { usePermissions } from "@/api/permissions";
import type { Team } from "@/api/types";
import { ChannelAgentField } from "@/components/channel-agent";
import { EntryFrame } from "@/components/entry-frame";
import { CopyId } from "@/components/facts";
import { Loading } from "@/components/link/parts";
import type { Picked } from "@/components/picker";
import { Button } from "@/components/ui/button";
import { chooseTheAgent } from "@/lib/ask";
import { DEVICE, providerName } from "@/lib/channels";

/** Turning the app on, and adding agents to it. */
export const CHANNEL_WRITE = "channel:write";

/** What one member sends an admin of a team whose app is not on: this page, for that team. */
function adminLink(teamId: string): string {
  return `${window.location.origin}/ui/link?team=${teamId}`;
}

/** Turning the app on for a team: a form for who may, and for anyone else a link to send to who does. */
export function TurnOn({
  team,
  title,
  otherwise,
  picker,
  onCancel,
  onTurnedOn,
  notYou,
}: {
  team: Pick<Team, "id" | "name">;
  title: string;
  /** What to do once an admin has done it. */
  otherwise: string;
  picker?: ReactNode;
  onCancel?: () => void;
  onTurnedOn: (channelId: string) => void;
  notYou: ReactNode;
}) {
  const perms = usePermissions(team.id);
  const qc = useQueryClient();
  const [agent, setAgent] = useState<Picked | null>(null);
  const [missing, setMissing] = useState(false);
  const [copied, setCopied] = useState<boolean | null>(null);

  const turnOn = useMutation({
    mutationFn: (agentId: string) =>
      createChannel(team.id, {
        provider: DEVICE,
        name: providerName(DEVICE),
        agent_id: agentId,
      }),
    onSuccess: (channel) => {
      onTurnedOn(channel.id);
      void qc.invalidateQueries({ queryKey: ["channels", team.id] });
      return qc.invalidateQueries({ queryKey: MY_DEVICE_CHANNELS });
    },
  });

  if (perms.isPending) {
    return (
      <EntryFrame title={title} why="">
        <Loading what="Reading what you may do" />
      </EntryFrame>
    );
  }
  if (!perms.can(CHANNEL_WRITE)) {
    const url = adminLink(team.id);
    const copy = async () => {
      try {
        await navigator.clipboard.writeText(url);
        setCopied(true);
      } catch {
        setCopied(false); // refused, or no clipboard over plain http
      }
    };
    return (
      <EntryFrame title={title} why={`An admin does that once for the whole team. ${otherwise}`}>
        <div className="space-y-5">
          {picker}
          <div className="space-y-2">
            <Button className="w-full" onClick={() => void copy()}>
              {copied ? "Copied" : "Copy a link for your admin"}
            </Button>
            {copied ? (
              <span role="status" className="sr-only">
                Copied
              </span>
            ) : null}
            {copied === false ? (
              <div role="alert" className="space-y-1 text-xs text-muted-foreground">
                <p>This browser would not copy it. Select it and copy it by hand:</p>
                <CopyId value={url} label="link" wrap />
              </div>
            ) : null}
          </div>
          {notYou}
        </div>
      </EntryFrame>
    );
  }
  return (
    <EntryFrame
      title={title}
      why="You can do it now for the whole team. Pick the agent that answers first."
    >
      <form
        className="space-y-5"
        onSubmit={(e) => {
          e.preventDefault();
          setMissing(!agent);
          if (agent) turnOn.mutate(agent.id);
        }}
      >
        {picker}
        <div className="space-y-1.5">
          <ChannelAgentField
            teamId={team.id}
            value={agent}
            onChange={(a) => {
              setAgent(a);
              setMissing(false);
            }}
            hint="It answers whatever is for no other agent. You can add more later."
          />
          {missing ? (
            <p role="alert" className="text-xs text-destructive">
              {chooseTheAgent("it")}
            </p>
          ) : null}
        </div>
        <div className="flex gap-2">
          <Button type="submit" className="flex-1" disabled={turnOn.isPending || turnOn.isSuccess}>
            {turnOn.isPending || turnOn.isSuccess ? "Turning it on…" : "Turn it on"}
          </Button>
          {onCancel ? (
            <Button type="button" variant="outline" onClick={onCancel}>
              Not now
            </Button>
          ) : null}
        </div>
        {turnOn.isError ? (
          <p role="alert" className="text-sm text-destructive">
            It was not turned on: {turnOn.error.message}
          </p>
        ) : null}
        {notYou}
      </form>
    </EntryFrame>
  );
}
