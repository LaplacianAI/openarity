/**
 * The agent a channel is answered by: chosen as it is connected, and given
 * another later. Every channel but the dashboard's own names one; a message
 * in any chat on it goes to that agent.
 */
import { useMutation, useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { toast } from "sonner";

import { getAgent, updateChannel } from "@/api";
import type { ListedChannel } from "@/api/types";
import { AgentPicker, AgentsUnread, NoAgentLink, useAgentsKnown } from "@/components/agent-picker";
import type { Picked } from "@/components/picker";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

/**
 * The agent, as a field of a form: its label, the search and what it means.
 * While the team's agents are read, a placeholder the picker's size; with
 * none, the way to make one; when they could not be read, the way to try
 * again.
 */
export function ChannelAgentField({
  teamId,
  value,
  onChange,
  hint,
  label = "Answered by",
  exclude,
}: {
  teamId: string;
  value: Picked | null;
  onChange: (p: Picked | null) => void;
  hint: string;
  label?: string;
  exclude?: string[];
}) {
  const id = useId();
  const known = useAgentsKnown(teamId);
  return (
    <div className="space-y-1.5">
      <span id={`${id}-label`} className="block text-sm font-medium">
        {label}
      </span>
      {known.state === "loading" ? (
        <Skeleton aria-hidden className="h-9 w-full" />
      ) : known.state === "some" ? (
        <>
          <AgentPicker
            teamId={teamId}
            value={value}
            onChange={onChange}
            exclude={exclude}
            field={{ id, labelId: `${id}-label` }}
          />
          <p className="text-xs text-muted-foreground">{hint}</p>
        </>
      ) : (
        <p className="rounded-md border border-dashed border-border-strong px-3 py-2 text-sm text-muted-foreground">
          {known.state === "none" ? (
            <NoAgentLink>
              This team has no agent yet, and a channel needs one to answer it.
            </NoAgentLink>
          ) : (
            <AgentsUnread retry={known.retry} />
          )}
        </p>
      )}
    </div>
  );
}

/** The agent's name, read for the sheet: a placeholder while it is, a line when it can't be. */
function AgentName({ teamId, agentId }: { teamId: string; agentId: string | undefined }) {
  const agent = useQuery({
    queryKey: ["agent", teamId, agentId],
    queryFn: () => getAgent(teamId, agentId as string),
    enabled: Boolean(agentId),
    retry: false,
  });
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
