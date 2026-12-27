import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { CalendarClock, Eye } from "lucide-react";

import { getSchedule, getWatcher } from "@/api";
import { isRefusal } from "@/api/client";
import { usePermissions } from "@/api/permissions";
import { READ_SCHEDULES, triggerKeys } from "@/api/scheduled";
import type { RunTrigger, Schedule, Watcher } from "@/api/types";
import { cn } from "@/lib/utils";

/**
 * What started a run nobody asked for: the schedule or watcher by its name,
 * linked to its page. Nothing for a run a person or an agent started.
 */
export function StartedBy({
  trigger,
  teamId,
  className,
}: {
  trigger: RunTrigger | undefined;
  teamId: string | undefined;
  className?: string;
}) {
  const opens = useOpens(trigger, teamId);
  return trigger ? <StartedByView trigger={trigger} opens={opens} className={className} /> : null;
}

/** The line itself, once whether the reader may open its page is known. */
export function StartedByView({
  trigger,
  opens,
  className,
}: {
  trigger: RunTrigger;
  opens: boolean;
  className?: string;
}) {
  const name = "min-w-0 truncate font-medium text-foreground";
  return (
    <p
      data-started-by={trigger.kind}
      className={cn("flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground", className)}
    >
      <TriggerIcon kind={trigger.kind} />
      <span className="shrink-0">Started by</span>{" "}
      {opens ? (
        <Link
          {...triggerPage(trigger)}
          className={cn(
            name,
            "rounded underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-ring",
          )}
        >
          {trigger.name}
        </Link>
      ) : (
        <span className={name}>{trigger.name}</span>
      )}
    </p>
  );
}

/**
 * Whether the reader may open its page. In a shared chat it is often another
 * member's, which the brain shows only to one who may manage it, so the brain
 * is asked for the item its page would read, and not again by each turn that
 * mounts after a refusal; one that failed for another reason is. Nothing is asked for a run nothing started.
 */
function useOpens(trigger: RunTrigger | undefined, teamId: string | undefined): boolean {
  const perms = usePermissions(trigger && teamId ? teamId : null);
  const { kind, id } = trigger ?? { kind: "schedule" as const, id: "" };
  const item = useQuery<Schedule | Watcher>({
    queryKey: triggerKeys.one(kind, teamId ?? null, id),
    queryFn: ({ signal }) =>
      kind === "schedule"
        ? getSchedule(teamId as string, id, signal)
        : getWatcher(teamId as string, id, signal),
    enabled: Boolean(trigger && teamId) && perms.can(READ_SCHEDULES),
    staleTime: 60_000,
    retryOnMount: (q) => !isRefusal(q.state.error),
  });
  return item.isSuccess;
}

/** The same under an agent's name in a list of runs, whose row is the link. */
export function StartedByLine({
  trigger,
  className,
}: {
  trigger: RunTrigger | undefined;
  className?: string;
}) {
  if (!trigger) return null;
  return (
    <span
      data-started-by={trigger.kind}
      title={`Started by ${trigger.name}`}
      className={cn("flex min-w-0 items-center gap-1 text-xs text-muted-foreground", className)}
    >
      <TriggerIcon kind={trigger.kind} />
      <span className="sr-only">Started by </span>
      <span className="truncate">{trigger.name}</span>
    </span>
  );
}

function TriggerIcon({ kind }: { kind: RunTrigger["kind"] }) {
  const Icon = kind === "watcher" ? Eye : CalendarClock;
  return <Icon aria-hidden className="size-3.5 shrink-0" />;
}

function triggerPage(t: RunTrigger) {
  return t.kind === "watcher"
    ? ({ to: "/ui/schedules/watchers/$watcherId", params: { watcherId: t.id } } as const)
    : ({ to: "/ui/schedules/$scheduleId", params: { scheduleId: t.id } } as const);
}
