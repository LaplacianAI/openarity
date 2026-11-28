import { Link } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { type ReactNode, useState } from "react";

import { WRITE_SCHEDULES } from "@/api/scheduled";
import { Time } from "@/components/facts";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import type { TriggerRights } from "@/lib/trigger-actions";

/** The breadcrumb, title and one line every schedule and watcher page opens with. */
export function TriggerHeader({
  crumb,
  title,
  line,
  actions,
}: {
  crumb: string;
  title: string;
  line?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <header className="space-y-2">
      <nav aria-label="Breadcrumb">
        <ol className="flex min-w-0 items-center gap-1 text-xs text-muted-foreground">
          <li>
            <Link
              to="/ui/schedules"
              search={{ view: crumb === "Watchers" ? "watchers" : undefined }}
              className="rounded underline-offset-4 hover:text-foreground hover:underline focus-visible:outline-2 focus-visible:outline-ring"
            >
              {crumb}
            </Link>
          </li>
          <li aria-hidden>
            <ChevronRight className="size-3" />
          </li>
          <li aria-current="page" className="min-w-0 truncate text-foreground">
            {title}
          </li>
        </ol>
      </nav>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <h1 className="min-w-0 truncate text-xl font-semibold tracking-tight">{title}</h1>
        {actions ? <div className="flex flex-wrap items-center gap-2">{actions}</div> : null}
      </div>
      {line ? <div className="text-sm text-muted-foreground">{line}</div> : null}
    </header>
  );
}

/** A form page's place while what it needs loads. */
export function FormLoading({ what }: { what: string }) {
  return (
    <div className="space-y-3" role="status" aria-label={`Loading ${what}`}>
      <Skeleton className="h-9 w-full max-w-md" />
      <Skeleton className="h-32 w-full max-w-2xl" />
      <Skeleton className="h-9 w-full max-w-md" />
    </div>
  );
}

/** Delete, asked first: what goes and what is kept. */
export function DeleteTrigger({
  name,
  kept,
  pending,
  problem,
  onDelete,
}: {
  name: string;
  kept: string;
  pending: boolean;
  problem: string | null;
  onDelete: () => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button
        type="button"
        size="sm"
        variant="ghost"
        className="text-destructive"
        onClick={() => setOpen(true)}
      >
        Delete
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Delete {name}?</DialogTitle>
            <DialogDescription>{kept}</DialogDescription>
          </DialogHeader>
          {problem ? (
            <p role="alert" className="text-sm text-destructive">
              {problem}
            </p>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setOpen(false)}>
              Keep it
            </Button>
            <Button type="button" variant="destructive" loading={pending} onClick={onDelete}>
              Delete
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

/** What an agent asked of one that runs, waiting for its maker's yes. */
export function AskStrip({
  says,
  since,
  canConfirm,
  pending,
  onConfirm,
}: {
  says: string;
  since: string;
  canConfirm: boolean;
  pending: boolean;
  onConfirm: () => void;
}) {
  return (
    <div className="flex flex-wrap items-center gap-3 rounded-md bg-surface px-3 py-2 text-sm">
      <p className="min-w-0 flex-1">
        An agent asked {says}, <Time iso={since} />. It runs as it is until you confirm; unconfirmed
        within the hour, the ask is dropped.
      </p>
      {canConfirm ? (
        <Button size="sm" loading={pending} onClick={onConfirm}>
          Confirm
        </Button>
      ) : null}
    </div>
  );
}

/** One action a page offers: what it does, and whether it is on its way. */
type Act = { pending: boolean; run: () => void };

/**
 * The actions a schedule's page and a watcher's page share, each offered to
 * whoever the brain lets do it: Resume, Pause and Delete need schedule:write;
 * Take over needs schedule:manage alone. A page passes its own beside them:
 * what comes first (Confirm, a secret), what runs it while it is active (Run
 * now, Look now), what follows Pause, and Edit.
 */
export function TriggerActions({
  rights,
  status,
  first,
  whileActive,
  afterPause,
  edit,
  resume,
  pause,
  takeOver,
  remove,
}: {
  rights: TriggerRights;
  status: string;
  first?: ReactNode;
  whileActive?: ReactNode;
  afterPause?: ReactNode;
  edit?: ReactNode;
  resume: Act;
  pause: Act;
  takeOver: Act;
  remove: Act & { name: string; kept: string; problem: string | null };
}) {
  const write = rights.write;
  return (
    <>
      {first}
      {write && status === "paused" ? (
        <Button size="sm" loading={resume.pending} onClick={resume.run}>
          Resume
        </Button>
      ) : null}
      {write && status === "active" ? (
        <>
          {whileActive}
          <Button size="sm" variant="outline" loading={pause.pending} onClick={pause.run}>
            Pause
          </Button>
          {afterPause}
        </>
      ) : null}
      {rights.takeOver ? (
        <Button size="sm" variant="outline" loading={takeOver.pending} onClick={takeOver.run}>
          Take over
        </Button>
      ) : null}
      {edit}
      {write ? (
        <DeleteTrigger
          name={remove.name}
          kept={remove.kept}
          pending={remove.pending}
          problem={remove.problem}
          onDelete={remove.run}
        />
      ) : null}
    </>
  );
}

/**
 * What the reader may not do here, and why: without schedule:write, nothing
 * but taking over; on another's, only pause, resume and delete, as its runs
 * are its maker's.
 */
export function RightsNote({
  rights,
  noun,
}: {
  rights: TriggerRights;
  noun: "schedule" | "watcher";
}) {
  if (rights.pending) return null;
  const runs = noun === "schedule" ? "run it" : "look now";
  let says: string | null = null;
  if (!rights.write) {
    says = rights.takeOver
      ? `You may take it over. Anything else needs ${WRITE_SCHEDULES} in the team.`
      : `Changing a ${noun} needs ${WRITE_SCHEDULES} in the team.`;
  } else if (rights.unknown) {
    says =
      "Who you are could not be read, so what only its maker may do is not offered. Reload the page to try again.";
  } else if (rights.mine === false) {
    says = `Made by someone else: you may pause, resume or delete it. Only its maker may ${runs}, confirm, or change what it does.`;
  }
  return says ? <p className="text-xs text-muted-foreground">{says}</p> : null;
}
