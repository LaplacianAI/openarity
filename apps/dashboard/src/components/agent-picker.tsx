/**
 * Choosing one of the team's agents: the search, and what the team's agents
 * are known to be while it is asked for. Used wherever one agent is chosen:
 * who answers a conversation, a channel, a schedule.
 */
import { skipToken, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRight } from "lucide-react";
import { type ReactNode, type RefObject, useId } from "react";

import { listAgents } from "@/api";
import { type Picked, Picker } from "@/components/picker";
import { Skeleton } from "@/components/ui/skeleton";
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
  /** `only` is the team's one agent, when it has no other. */
  | { state: "some"; only: Picked | null };

export function useAgentsKnown(teamId: string | null): AgentsKnown {
  const any = useQuery({
    queryKey: ["agents", teamId, "any"],
    queryFn: teamId !== null ? () => listAgents(teamId, null, { limit: 2 }) : skipToken,
  });
  if (any.isError) return { state: "error", retry: () => void any.refetch() };
  if (any.data === undefined) return { state: "loading" };
  const [first, second] = any.data.items;
  if (!first) return { state: "none" };
  return { state: "some", only: second ? null : { id: first.id, name: first.name } };
}

/** One agent of the team, searched for by name: the single-select picker. */
export function AgentPicker({
  teamId,
  value,
  onChange,
  field,
  exclude,
  unavailable,
  placeholder = "Choose an agent",
  label = "Agents",
}: {
  teamId: string;
  value: Picked | null;
  onChange: (p: Picked | null) => void;
  /** The field's id, the id of what labels it, and whether it is quiet in a table row. */
  field: {
    id: string;
    labelId: string;
    quiet?: boolean;
    describedBy?: string;
    wrong?: boolean;
    ref?: RefObject<HTMLButtonElement | null>;
  };
  /** Agents not offered, such as the one already chosen. */
  exclude?: string[];
  /** Agents listed but not choosable, each with why. */
  unavailable?: Record<string, string>;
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
      unavailable={unavailable}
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

/**
 * One agent, as a field of a form that needs one: its label, the search, and
 * what it means, or what is wrong. While the team's agents are read, a
 * placeholder the picker's size; with none, the way to make one; when they
 * could not be read, the way to try again.
 */
export function AgentField({
  teamId,
  value,
  onChange,
  label,
  hint,
  none,
  problem,
  fieldRef,
  exclude,
  unavailable,
  searchLabel,
}: {
  teamId: string;
  value: Picked | null;
  onChange: (p: Picked | null) => void;
  label: string;
  hint: string;
  /** Said when the team has no agent, before the way to make one. */
  none: string;
  /** Why the form was not taken, said in the hint's place. */
  problem?: string | null;
  /** The field itself, for a form that moves the focus to it. */
  fieldRef?: RefObject<HTMLButtonElement | null>;
  exclude?: string[];
  unavailable?: Record<string, string>;
  searchLabel?: string;
}) {
  const id = useId();
  const known = useAgentsKnown(teamId);
  const blocked = agentsBlockedNotice(known, none);
  let body: ReactNode;
  if (blocked) {
    body = (
      <p className="rounded-md border border-dashed border-border-strong px-3 py-2 text-sm text-muted-foreground">
        {blocked}
      </p>
    );
  } else if (known.state === "loading") {
    body = <Skeleton aria-hidden className="h-9 w-full" />;
  } else {
    body = (
      <>
        <AgentPicker
          teamId={teamId}
          value={value}
          onChange={onChange}
          exclude={exclude}
          unavailable={unavailable}
          label={searchLabel}
          field={{
            id,
            labelId: `${id}-label`,
            describedBy: `${id}-says`,
            wrong: Boolean(problem),
            ref: fieldRef,
          }}
        />
        <p
          id={`${id}-says`}
          className={problem ? "text-xs text-destructive" : "text-xs text-muted-foreground"}
        >
          {problem ?? hint}
        </p>
      </>
    );
  }
  return (
    <div className="space-y-1.5">
      <span id={`${id}-label`} className="block text-sm font-medium">
        {label}
      </span>
      {body}
    </div>
  );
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
