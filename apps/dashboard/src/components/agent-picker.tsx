/**
 * Choosing one of the team's agents: the search, and what the team's agents
 * are known to be while it is asked for. Used wherever one agent is chosen:
 * who answers a conversation, a channel, a schedule.
 */
import { skipToken, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRight } from "lucide-react";
import type { ReactNode } from "react";

import { getAgent, listAgents } from "@/api";
import { type Picked, Picker } from "@/components/picker";
import { PICK_PAGE } from "@/lib/team-settings/catalogue";

/** The team's agents searched by name, a page at a time. */
function searchAgents(teamId: string) {
  return (q: string) =>
    listAgents(teamId, null, { q, limit: PICK_PAGE }).then((page) => ({
      items: page.items.map((a) => ({ id: a.id, name: a.name })),
      more: Boolean(page.next_cursor),
    }));
}

/**
 * Whether the team has agents: unknown while asked for, or when the brain
 * could not say (with the way to ask again), none, or some. Unknown is never
 * read as some: a form that needs an agent waits rather than fails later.
 */
export type AgentsKnown =
  | { state: "loading" }
  | { state: "error"; retry: () => void }
  | { state: "none" }
  | { state: "some" };

export function useAgentsKnown(teamId: string | null): AgentsKnown {
  const any = useQuery({
    queryKey: ["agents", teamId, "any"],
    queryFn: teamId !== null ? () => listAgents(teamId, null, { limit: 1 }) : skipToken,
  });
  if (any.isError) return { state: "error", retry: () => void any.refetch() };
  if (any.data === undefined) return { state: "loading" };
  return { state: any.data.items.length === 0 ? "none" : "some" };
}

/**
 * One agent of the team, read by its id as it is now: its current name, or
 * an error for one deleted since or not in the team. Nothing is read for no
 * team or no id. Not retried: a missing agent stays missing.
 */
export function useAgent(teamId: string | null, id: string | undefined) {
  return useQuery({
    queryKey: ["agent", teamId, id],
    queryFn: teamId !== null && id ? () => getAgent(teamId, id) : skipToken,
    retry: false,
  });
}

/** One agent of the team, searched for by name: the single-select picker. */
export function AgentPicker({
  teamId,
  value,
  onChange,
  field,
  exclude,
  placeholder = "Choose an agent",
  label = "Agents",
}: {
  teamId: string;
  value: Picked | null;
  onChange: (p: Picked | null) => void;
  /** The field's id, and the id of what labels it. */
  field: { id: string; labelId: string };
  /** Agents not offered, such as the one already chosen. */
  exclude?: string[];
  placeholder?: string;
  /** The search's own name, read out with its list. */
  label?: string;
}) {
  return (
    <Picker
      label={label}
      noun="agent"
      max={1}
      value={value ? [value] : []}
      onChange={(next) => onChange(next[0] ?? null)}
      search={searchAgents(teamId)}
      searchKey={["agents", teamId]}
      exclude={exclude}
      field={{ ...field, placeholder }}
    />
  );
}

/** The way to make the team's first agent, after a line saying why it's needed. */
export function NoAgentLink({ children }: { children: ReactNode }) {
  return (
    <>
      {children}{" "}
      <Link
        to="/ui/agents/new"
        className="inline-flex items-center gap-1 font-medium text-foreground underline underline-offset-4"
      >
        Create an agent
        <ArrowRight aria-hidden className="size-3" />
      </Link>
    </>
  );
}

/**
 * What stands in for a picker the team's agents keep from being used: with
 * none, the line saying so and the way to make one; when they could not be
 * read, the way to ask again; otherwise nothing, and the picker shows.
 */
export function agentsBlockedNotice(known: AgentsKnown, none: ReactNode): ReactNode {
  if (known.state === "none") return <NoAgentLink>{none}</NoAgentLink>;
  if (known.state === "error") return <AgentsUnread retry={known.retry} />;
  return null;
}

/** The brain could not say what agents the team has, and the way to ask again. */
export function AgentsUnread({ retry }: { retry: () => void }) {
  return (
    <>
      Couldn't load the team's agents.{" "}
      <button
        type="button"
        onClick={retry}
        className="font-medium text-foreground underline underline-offset-4"
      >
        Try again
      </button>
    </>
  );
}
