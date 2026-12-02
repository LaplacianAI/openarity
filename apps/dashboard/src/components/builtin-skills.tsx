import { useMutation, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRight, Check, Info } from "lucide-react";
import { toast } from "sonner";

import { importSkill, listAllSkills, listBuiltinSkills } from "@/api";
import { TEAM_SETTINGS, usePermissions } from "@/api/permissions";
import type { BuiltinSkill } from "@/api/types";
import { useTeamSettings } from "@/components/settings/shell";
import { ErrorState } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { type BuiltinNeed, type BuiltinOffer, builtinNeeds, builtinOffer } from "@/lib/skills";

/**
 * The skills this brain ships, each added with one press. They stay in the
 * sheet once added, so a team can take several in turn.
 */
export function BuiltinSkills({ teamId, onChanged }: { teamId: string; onChanged: () => void }) {
  const catalog = useQuery({
    // The brain's own list: it changes only with the brain.
    queryKey: ["builtin-skills", teamId],
    queryFn: () => listBuiltinSkills(teamId),
    staleTime: Number.POSITIVE_INFINITY,
  });
  // Every skill the team has, not a page of them: a name taken on page three
  // still blocks one. Under ["skills", teamId], so an add reads it again.
  const team = useQuery({
    queryKey: ["skills", teamId, "all"],
    queryFn: ({ signal }) => listAllSkills(teamId, signal),
  });
  const settings = useTeamSettings(teamId);
  const needs = builtinNeeds(settings.data);
  // Said once when every skill needs the same, as the ones shipped today do.
  const needed = new Set(catalog.data?.skills.map((b) => b.compatibility));
  const shared = needed.size === 1 ? [...needed][0] : null;

  if (catalog.isPending || team.isPending) {
    return (
      <div className="space-y-1" role="status" aria-label="Loading the built-in skills">
        <Skeleton className="h-14 w-full" />
        <Skeleton className="h-14 w-full" />
      </div>
    );
  }
  const list = catalog.data;
  const own = team.data;
  // Only a list never read is an error in place of the tab. A read again
  // that fails keeps what was read, and says so above it.
  if (!list || !own) {
    const failed = list ? team : catalog;
    return (
      <ErrorState
        what="the built-in skills"
        error={failed.error}
        onRetry={() => failed.refetch()}
        retrying={failed.isRefetching}
      />
    );
  }
  if (list.skills.length === 0) {
    return <p className="text-sm text-muted-foreground">This brain ships no skills of its own.</p>;
  }
  const stale = [catalog, team].filter((q) => q.isError);

  return (
    <div className="space-y-3">
      <p className="text-sm text-muted-foreground">
        Skills this brain ships, from Anthropic's skills (Apache 2.0).
        {shared ? ` ${shared}` : null}
      </p>
      {needs ? <Needs what={needs} teamId={teamId} /> : null}
      {stale.length > 0 ? (
        <div role="alert" className="flex items-center justify-between gap-3 text-xs text-warning">
          <span>The team's skills could not be read again, so this shows them as last read.</span>
          <Button
            size="sm"
            variant="outline"
            loading={stale.some((q) => q.isRefetching)}
            onClick={() => {
              for (const q of stale) void q.refetch();
            }}
          >
            Try again
          </Button>
        </div>
      ) : null}
      <ul aria-label="Built-in skills" className="divide-y divide-rule rounded-lg bg-card">
        {list.skills.map((b) => (
          <BuiltinRow
            key={b.name}
            teamId={teamId}
            skill={b}
            offer={builtinOffer(b, own)}
            // Until the team's skills are read again after an add, what the
            // press did is what is known.
            settling={team.isFetching}
            needs={shared ? null : b.compatibility}
            onChanged={onChanged}
          />
        ))}
      </ul>
    </div>
  );
}

function BuiltinRow({
  teamId,
  skill,
  offer,
  settling,
  needs,
  onChanged,
}: {
  teamId: string;
  skill: BuiltinSkill;
  offer: BuiltinOffer;
  /** The team's skills are being read again. */
  settling: boolean;
  /** What this one needs to run, when it is not said once for all. */
  needs: string | null;
  onChanged: () => void;
}) {
  const add = useMutation({
    mutationFn: () => importSkill(teamId, skill.source),
    onSuccess: () => toast.success(`Added ${skill.name}`),
    // Either way the team's skills are read again: a refusal is most often a
    // name taken since, and the row then says whose.
    onSettled: onChanged,
  });
  // Once read again, the team's skills say: a skill since deleted is offered
  // again rather than kept as added.
  const added = offer === "added" || (add.isSuccess && settling);

  return (
    <li className="flex items-start gap-3 px-3 py-2.5">
      <div className="min-w-0 flex-1 space-y-0.5">
        <p className="text-sm font-medium">{skill.name}</p>
        <p className="line-clamp-2 text-xs text-muted-foreground">{skill.description}</p>
        {needs ? <p className="text-xs text-muted-foreground">{needs}</p> : null}
        {offer === "taken" ? (
          <p className="text-xs text-muted-foreground">
            This team has a skill of its own named {skill.name}.
          </p>
        ) : null}
        {add.isError && offer === "add" ? (
          <p role="alert" className="text-xs text-destructive">
            {add.error.message}
          </p>
        ) : null}
      </div>
      <div className="shrink-0 pt-0.5" role="status">
        {added ? (
          <span className="inline-flex h-8 items-center gap-1 text-xs text-muted-foreground">
            <Check aria-hidden className="size-3.5" />
            Added
          </span>
        ) : offer === "add" ? (
          <Button
            size="sm"
            variant="outline"
            loading={add.isPending}
            aria-label={`Add ${skill.name}`}
            onClick={() => add.mutate()}
          >
            Add
          </Button>
        ) : null}
      </div>
    </li>
  );
}

const NEEDS = {
  sandbox: {
    state: "This team has no sandbox yet. These skills can be added now, and work once it has one.",
    change: "Choose a sandbox in team settings",
    ask: "A team admin can choose one in team settings.",
  },
  standard: {
    state:
      "This team's rooms run Lite. These skills can be added now, and work once they run Standard.",
    change: "Choose Standard in team settings",
    ask: "A team admin can choose Standard in team settings.",
  },
} satisfies Record<BuiltinNeed, { state: string; change: string; ask: string }>;

/**
 * What the team's rooms lack to run these skills: where to change it for one
 * who can, and who can for one who cannot.
 */
function Needs({ what, teamId }: { what: BuiltinNeed; teamId: string }) {
  const perms = usePermissions(teamId);
  // Read already: the sheet is opened from Add skill, offered only once the
  // same permissions are known.
  const copy = NEEDS[what];
  return (
    <p className="flex items-start gap-2 text-xs text-muted-foreground">
      <Info aria-hidden className="mt-px size-3.5 shrink-0" />
      <span className="min-w-0">
        {copy.state}{" "}
        {perms.can(TEAM_SETTINGS) ? (
          <Link
            to="/ui/settings/tools"
            className="inline-flex items-center gap-1 font-medium text-foreground underline underline-offset-4"
          >
            {copy.change}
            <ArrowRight aria-hidden className="size-3" />
          </Link>
        ) : (
          copy.ask
        )}
      </span>
    </p>
  );
}
