import { Link } from "@tanstack/react-router";
import { CalendarClock, Eye } from "lucide-react";

import { usePermissions } from "@/api/permissions";
import { READ_SCHEDULES } from "@/api/scheduled";
import type { RunTrigger } from "@/api/types";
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
  // Asked only for a link to offer: most runs have no trigger.
  const perms = usePermissions(trigger && teamId ? teamId : null);
  if (!trigger) return null;
  const name = "min-w-0 truncate font-medium text-foreground";
  return (
    <p
      data-started-by={trigger.kind}
      className={cn("flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground", className)}
    >
      <TriggerIcon kind={trigger.kind} />
      <span className="shrink-0">Started by</span>{" "}
      {/* Its page takes schedule:read; its name comes with the run. */}
      {perms.can(READ_SCHEDULES) ? (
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
