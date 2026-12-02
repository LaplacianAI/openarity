import { useMutation, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRight, Check, CircleArrowUp, Info } from "lucide-react";
import { toast } from "sonner";

import { getTeamSettings, importSkill, listBuiltinSkills } from "@/api";
import type { BuiltinSkill, ListedSkill } from "@/api/types";
import { ErrorState } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { builtinNeeds, builtinOffer } from "@/lib/skills";

/**
 * The skills this brain ships, each added with one press. They stay in the
 * sheet once added, so a team can take several in turn.
 */
export function BuiltinSkills({
  teamId,
  team,
  onAdded,
}: {
  teamId: string;
  /** The team's skills as loaded so far, to say which are in already. */
  team: ListedSkill[];
  onAdded: () => void;
}) {
  const catalog = useQuery({
    queryKey: ["skills", teamId, "builtin"],
    queryFn: () => listBuiltinSkills(teamId),
  });
  const settings = useQuery({
    queryKey: ["settings", teamId],
    queryFn: () => getTeamSettings(teamId),
  });
  const needs = builtinNeeds(settings.data);
  // Said once when every skill needs the same, as the ones shipped today do.
  const needed = new Set(catalog.data?.skills.map((b) => b.compatibility));
  const shared = needed.size === 1 ? [...needed][0] : null;

  return (
    <div className="space-y-3">
      <p className="text-sm text-muted-foreground">
        Skills this brain ships, from Anthropic's skills (Apache 2.0).
        {shared ? ` ${shared}` : null}
      </p>
      {needs ? <Needs what={needs} /> : null}

      {catalog.isPending ? (
        <div className="space-y-1" role="status" aria-label="Loading the built-in skills">
          <Skeleton className="h-14 w-full" />
          <Skeleton className="h-14 w-full" />
        </div>
      ) : catalog.isError ? (
        <ErrorState
          what="the built-in skills"
          error={catalog.error}
          onRetry={() => catalog.refetch()}
          retrying={catalog.isRefetching}
        />
      ) : (
        <ul aria-label="Built-in skills" className="divide-y divide-rule rounded-lg bg-card">
          {catalog.data.skills.map((b) => (
            <BuiltinRow
              key={b.name}
              teamId={teamId}
              skill={b}
              offer={builtinOffer(b, team)}
              needs={shared ? null : b.compatibility}
              onAdded={onAdded}
            />
          ))}
        </ul>
      )}
    </div>
  );
}

function BuiltinRow({
  teamId,
  skill,
  offer,
  needs,
  onAdded,
}: {
  teamId: string;
  skill: BuiltinSkill;
  offer: ReturnType<typeof builtinOffer>;
  /** What this one needs to run, when it is not said once for all. */
  needs: string | null;
  onAdded: () => void;
}) {
  const add = useMutation({
    mutationFn: () => importSkill(teamId, skill.source),
    onSuccess: () => {
      toast.success(`Added ${skill.name}`);
      onAdded();
    },
  });
  const descId = `builtin-${skill.name}-about`;

  return (
    <li className="flex items-start gap-3 px-3 py-2.5">
      <div className="min-w-0 flex-1 space-y-0.5">
        <p className="text-sm font-medium">{skill.name}</p>
        <p id={descId} className="line-clamp-2 text-xs text-muted-foreground">
          {skill.description}
        </p>
        {needs ? <p className="text-xs text-muted-foreground">{needs}</p> : null}
        {offer === "taken" ? (
          <p className="text-xs text-muted-foreground">
            This team has a skill of its own named {skill.name}.
          </p>
        ) : null}
        {add.isError ? (
          <p role="alert" className="text-xs text-destructive">
            {add.error.message}
          </p>
        ) : null}
      </div>
      <div className="shrink-0 pt-0.5">
        {offer === "added" || add.isSuccess ? (
          <span className="inline-flex h-8 items-center gap-1 text-xs text-muted-foreground">
            <Check aria-hidden className="size-3.5" />
            Added
          </span>
        ) : offer === "add" ? (
          <Button
            size="sm"
            variant="outline"
            loading={add.isPending}
            aria-describedby={descId}
            onClick={() => add.mutate()}
          >
            Add
          </Button>
        ) : null}
      </div>
    </li>
  );
}

/** What the team's rooms lack to run these skills, and where to change it. */
function Needs({ what }: { what: "sandbox" | "standard" }) {
  return (
    <p className="flex items-start gap-2 text-xs text-muted-foreground">
      <Info aria-hidden className="mt-px size-3.5 shrink-0" />
      <span className="min-w-0">
        {what === "sandbox"
          ? "This team has no sandbox yet. They can be added now, and work once it has one."
          : "This team's rooms run Lite. They can be added now, and work once they run Standard."}{" "}
        <Link
          to="/ui/settings/tools"
          className="inline-flex items-center gap-1 font-medium text-foreground underline underline-offset-4"
        >
          {what === "sandbox"
            ? "Choose a sandbox in team settings"
            : "Choose Standard in team settings"}
          <ArrowRight aria-hidden className="size-3" />
        </Link>
      </span>
    </p>
  );
}

/** A built-in skill this brain ships a different version of. */
export function UpdateReady() {
  return (
    <span className="inline-flex items-center gap-1 text-xs text-waiting">
      <CircleArrowUp aria-hidden className="size-3.5" />
      Update ready
    </span>
  );
}
