/**
 * Who answers a new conversation. Every conversation on the dashboard is
 * started with an agent of the team, and keeps it: the brain answers nothing
 * a start does not name (the builder aside, which names itself).
 *
 * The choice starts as the one this person made last in this team, else the
 * team's hub agent, else nothing; a team with no agent yet is told so, with
 * the way to make one, and nothing can be sent.
 */
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRight } from "lucide-react";
import { useId, useState } from "react";

import { getTeamSettings, listAgents } from "@/api";
import { type Picked, Picker } from "@/components/picker";
import { PICK_PAGE } from "@/lib/team-settings/catalogue";
import { cn } from "@/lib/utils";

const KEY = (teamId: string) => `openarity:answerer:${teamId}`;

function remembered(teamId: string): Picked | null {
  try {
    const raw = window.localStorage.getItem(KEY(teamId));
    if (!raw) return null;
    const p = JSON.parse(raw) as Partial<Picked>;
    return typeof p.id === "string" && typeof p.name === "string"
      ? { id: p.id, name: p.name }
      : null;
  } catch {
    return null;
  }
}

function remember(teamId: string, p: Picked | null) {
  try {
    if (p) window.localStorage.setItem(KEY(teamId), JSON.stringify(p));
    else window.localStorage.removeItem(KEY(teamId));
  } catch {
    // Storage refused: the choice lasts as long as the page.
  }
}

/** The agent searched for by name, a page at a time, as the hub's picker does. */
export function searchAgents(teamId: string) {
  return (q: string) =>
    listAgents(teamId, null, { q, limit: PICK_PAGE }).then((page) => ({
      items: page.items.map((a) => ({ id: a.id, name: a.name })),
      more: Boolean(page.next_cursor),
    }));
}

export type Answerer = {
  /** The agent chosen, or null while none is. */
  agent: Picked | null;
  choose: (p: Picked | null) => void;
  /** Whether the team has no agent at all, once that is known. */
  none: boolean;
  /** Forgets a choice the brain refused, such as an agent deleted since. */
  forget: () => void;
};

export function useAnswerer(teamId: string): Answerer {
  const [chosen, setChosen] = useState<{ team: string; agent: Picked | null } | null>(null);
  const settings = useQuery({
    queryKey: ["settings", teamId],
    queryFn: () => getTeamSettings(teamId),
    enabled: teamId !== "",
  });
  const none = useNoAgents(teamId);
  // A choice made here is this team's; another team starts from its own.
  const mine = chosen?.team === teamId ? chosen : null;
  const agent = mine ? mine.agent : (remembered(teamId) ?? settings.data?.hub ?? null);
  const choose = (p: Picked | null) => {
    setChosen({ team: teamId, agent: p });
    remember(teamId, p);
  };
  return {
    agent,
    choose,
    none,
    forget: () => choose(null),
  };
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
  if (answerer.none) {
    return (
      <p className={cn("text-xs text-muted-foreground", className)}>
        No agent can answer yet: this team has none.{" "}
        <Link
          to="/ui/agents/new"
          className="inline-flex items-center gap-1 font-medium text-foreground underline underline-offset-4"
        >
          Create an agent
          <ArrowRight aria-hidden className="size-3" />
        </Link>
      </p>
    );
  }
  return (
    <div className={cn("flex min-w-0 items-center gap-2", className)}>
      <span id={`${id}-label`} className="shrink-0 text-xs text-muted-foreground">
        Answered by
      </span>
      <div className="min-w-0 flex-1 sm:w-56 sm:flex-none">
        <Picker
          label="Agents"
          noun="agent"
          max={1}
          value={answerer.agent ? [answerer.agent] : []}
          onChange={(next) => answerer.choose(next[0] ?? null)}
          search={searchAgents(teamId)}
          searchKey={["agents", teamId]}
          field={{ id, labelId: `${id}-label`, placeholder: "Choose an agent" }}
        />
      </div>
    </div>
  );
}

/** Whether the team has no agent at all, once that is known. */
export function useNoAgents(teamId: string): boolean {
  const any = useQuery({
    queryKey: ["agents", teamId, "any"],
    queryFn: () => listAgents(teamId, null, { limit: 1 }),
    enabled: teamId !== "",
  });
  return any.data !== undefined && any.data.items.length === 0;
}

/**
 * The agent a channel is answered by, as a field of a form: its label, the
 * search, and what it means. In a team with no agent, the way to make one.
 */
export function AgentField({
  teamId,
  value,
  onChange,
  label = "Agent that answers",
  hint,
}: {
  teamId: string;
  value: Picked | null;
  onChange: (p: Picked | null) => void;
  label?: string;
  hint: string;
}) {
  const id = useId();
  const none = useNoAgents(teamId);
  return (
    <div className="space-y-1.5">
      <span id={`${id}-label`} className="block text-sm font-medium">
        {label}
      </span>
      {none ? (
        <p className="rounded-md border border-dashed border-border-strong px-3 py-2 text-sm text-muted-foreground">
          This team has no agent yet, and a channel needs one to answer it.{" "}
          <Link
            to="/ui/agents/new"
            className="inline-flex items-center gap-1 font-medium text-foreground underline underline-offset-4"
          >
            Create an agent
            <ArrowRight aria-hidden className="size-3" />
          </Link>
        </p>
      ) : (
        <>
          <Picker
            label="Agents"
            noun="agent"
            max={1}
            value={value ? [value] : []}
            onChange={(next) => onChange(next[0] ?? null)}
            search={searchAgents(teamId)}
            searchKey={["agents", teamId]}
            field={{ id, labelId: `${id}-label`, placeholder: "Choose an agent" }}
          />
          <p className="text-xs text-muted-foreground">{hint}</p>
        </>
      )}
    </div>
  );
}
