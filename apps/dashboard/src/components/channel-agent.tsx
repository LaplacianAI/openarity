/**
 * The agent a channel is answered by: chosen as it is connected, and given
 * another later. Every channel but the dashboard's own names one; a message
 * in any chat on it goes to that agent.
 */

import { useMutation } from "@tanstack/react-query";
import { useState } from "react";
import { toast } from "sonner";
import { updateChannel } from "@/api";
import { useAgent } from "@/api/agents";
import type { ListedChannel } from "@/api/types";
import { AgentField } from "@/components/agent-picker";
import type { Picked } from "@/components/picker";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

/** The agent that answers a channel, as a field of a form. */
export function ChannelAgentField({
  label = "Answered by",
  ...field
}: {
  teamId: string;
  value: Picked | null;
  onChange: (p: Picked | null) => void;
  hint: string;
  label?: string;
  exclude?: string[];
  unavailable?: Record<string, string>;
}) {
  return (
    <AgentField
      {...field}
      label={label}
      none="This team has no agent yet, and a channel needs one to answer it."
    />
  );
}

/** The agent's name, read for the sheet: a placeholder while it is, a line when it can't be. */
function AgentName({ teamId, agentId }: { teamId: string; agentId: string | undefined }) {
  const agent = useAgent(teamId, agentId);
  // A channel from before every one named its agent, read by an old brain.
  if (!agentId) return <>No agent: nothing answers it.</>;
  if (agent.data) return <span className="font-medium">{agent.data.name}</span>;
  if (agent.isError) return <>An agent you can't read here.</>;
  return <Skeleton className="inline-block h-4 w-24 align-middle" />;
}

/**
 * The agent that answers a channel, and, with channel:write, another given
 * in its place: chosen, then saved, so a slip of the search changes nothing.
 * The agent it has is not offered.
 */
export function AnsweredBy({
  teamId,
  channel,
  canWrite,
  onChanged,
}: {
  teamId: string;
  channel: ListedChannel;
  canWrite: boolean;
  onChanged: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [next, setNext] = useState<Picked | null>(null);
  const close = () => {
    setOpen(false);
    setNext(null);
    save.reset();
  };
  const save = useMutation({
    mutationFn: (to: Picked) => updateChannel(teamId, channel.id, { agent_id: to.id }),
    onSuccess: (_, to) => {
      toast.success(`${to.name} answers ${channel.name} now`);
      close();
      onChanged();
    },
  });
  return (
    <>
      <AgentName teamId={teamId} agentId={channel.agent_id} />
      {canWrite && !open ? (
        <Button variant="outline" size="sm" className="mt-2 block" onClick={() => setOpen(true)}>
          Give it another agent
        </Button>
      ) : null}
      {canWrite && open ? (
        <form
          className="mt-2 space-y-2"
          onSubmit={(e) => {
            e.preventDefault();
            if (next) save.mutate(next);
          }}
        >
          <ChannelAgentField
            teamId={teamId}
            label="Another agent"
            value={next}
            onChange={(p) => {
              setNext(p);
              save.reset();
            }}
            exclude={channel.agent_id ? [channel.agent_id] : undefined}
            hint="The next message in any chat on this channel goes to it. A run already at work finishes with the agent it has."
          />
          {save.isError ? (
            <p role="alert" className="text-sm text-destructive">
              {save.error.message}
            </p>
          ) : null}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" size="sm" disabled={!next} loading={save.isPending}>
              {next ? `Give it to ${next.name}` : "Give it to…"}
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={close}
              disabled={save.isPending}
            >
              Cancel
            </Button>
          </div>
        </form>
      ) : null}
    </>
  );
}
