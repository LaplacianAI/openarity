/**
 * Who answers a new conversation. Every conversation on the dashboard is
 * started with an agent of the team, and keeps it: the brain answers nothing
 * a start does not name (the builder aside, which names itself).
 *
 * The choice starts as the one this person made last in this team
 * (`lib/answerer.ts`), else the team's hub agent, else nothing; a team with
 * no agent yet is told so, with the way to make one, and nothing can be sent.
 */
import { useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { getAgent, getTeamSettings } from "@/api";
import {
  AgentPicker,
  type AgentsKnown,
  agentsBlocked,
  useAgentsKnown,
} from "@/components/agent-picker";
import type { Picked } from "@/components/picker";
import { Skeleton } from "@/components/ui/skeleton";
import { keepAnswerer, useKeptAnswerer } from "@/lib/answerer";
import { cn } from "@/lib/utils";

export type Answerer = {
  /** The agent chosen, or null while none is. */
  agent: Picked | null;
  choose: (p: Picked | null) => void;
  /** What the team's agents are known to be. */
  agents: AgentsKnown;
  /** Whether who answers is still being read: nothing is said about it yet. */
  loading: boolean;
  /** Forgets a choice the brain refused, such as an agent deleted since. */
  forget: () => void;
};

/**
 * Who answers what this person starts in teamId. No team, or not enabled
 * (a palette that is closed, a caller who can't start runs), reads nothing.
 */
export function useAnswerer(
  teamId: string | null,
  { enabled = true }: { enabled?: boolean } = {},
): Answerer {
  const team = enabled ? teamId : null;
  const kept = useKeptAnswerer(team);
  const settings = useQuery({
    queryKey: ["settings", team],
    queryFn: () => getTeamSettings(team as string),
    // The hub agent is only the default: a kept choice needs no settings.
    enabled: team !== null && kept === undefined,
  });
  const agents = useAgentsKnown(team);
  // The name kept is the one it had when chosen: read it as it is now, so a
  // renamed agent shows its new one.
  const current = useQuery({
    queryKey: ["agent", team, kept?.id],
    queryFn: () => getAgent(team as string, kept?.id as string),
    enabled: team !== null && Boolean(kept),
    retry: false,
  });
  const named = kept && current.data ? { id: kept.id, name: current.data.name } : kept;
  const agent = named !== undefined ? named : (settings.data?.hub ?? null);
  const choose = (p: Picked | null) => {
    if (team !== null) keepAnswerer(team, p);
  };
  return {
    agent,
    choose,
    agents,
    loading:
      team !== null && (agents.state === "loading" || (kept === undefined && settings.isPending)),
    forget: () => choose(null),
  };
}

/** Whether the team has agents and none is chosen yet: the one thing holding a send. */
export function unchosen(a: Answerer): boolean {
  return !a.loading && a.agent === null && a.agents.state === "some";
}

/**
 * The choice, as a field: a search of the team's agents that holds one. In
 * a team with none, a line saying so and the way to make one.
 */
export function AnswererField({
  teamId,
  answerer,
  className,
}: {
  teamId: string;
  answerer: Answerer;
  className?: string;
}) {
  const id = useId();
  const blocked = agentsBlocked(answerer.agents, "No agent can answer yet: this team has none.");
  if (blocked) return <p className={cn("text-xs text-muted-foreground", className)}>{blocked}</p>;
  return (
    <div className={cn("flex min-w-0 items-center gap-2", className)}>
      <span id={`${id}-label`} className="shrink-0 text-xs text-muted-foreground">
        Answered by
      </span>
      <div className="min-w-0 flex-1 sm:w-56 sm:flex-none">
        {answerer.loading ? (
          // The width of the picker it becomes, so nothing moves when it does.
          <Skeleton aria-hidden className="h-8 w-full" />
        ) : (
          <AgentPicker
            teamId={teamId}
            value={answerer.agent}
            onChange={answerer.choose}
            field={{ id, labelId: `${id}-label` }}
          />
        )}
      </div>
    </div>
  );
}
