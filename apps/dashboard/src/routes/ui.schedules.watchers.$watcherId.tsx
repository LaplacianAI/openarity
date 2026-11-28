import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { ArrowRight } from "lucide-react";
import { useState } from "react";

import {
  checkWatcherNow,
  confirmWatcher,
  deleteWatcher,
  getAgent,
  getWatcher,
  listWatcherChecks,
  rollWatcherSecret,
  takeOverWatcher,
  updateWatcher,
} from "@/api";
import { nextCursorOf } from "@/api/client";
import { triggerKeys } from "@/api/scheduled";
import { useCurrentTeam } from "@/api/session";
import type { Watcher } from "@/api/types";
import { CopyId, KeyValue, KeyValues, Time } from "@/components/facts";
import { WatcherForm } from "@/components/schedule-form";
import { AskStrip, DeleteTrigger, RightsNote, TriggerHeader } from "@/components/schedule-page";
import { SecretReveal } from "@/components/secret-reveal";
import { ErrorState } from "@/components/states";
import { StatusPill } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { LoadMore } from "@/components/ui-bits";
import { SaveBar } from "@/components/unsaved";
import { type WatcherDraft, watcherDraftOf, watcherUpdate } from "@/lib/schedule-draft";
import { checkSays, statusWord, watcherFinding, watchesSays } from "@/lib/schedules";
import { useTriggerActions, useTriggerRights } from "@/lib/trigger-actions";
import { lengthSays } from "@/lib/when";

export const Route = createFileRoute("/ui/schedules/watchers/$watcherId")({
  component: WatcherScreen,
});

function WatcherScreen() {
  const { watcherId } = Route.useParams();
  const { teamId } = useCurrentTeam();
  const watcher = useQuery({
    queryKey: triggerKeys.one("watcher", teamId, watcherId),
    queryFn: ({ signal }) => getWatcher(teamId as string, watcherId, signal),
    enabled: Boolean(teamId),
  });
  if (!teamId || watcher.isPending) {
    return (
      <div className="space-y-4" role="status" aria-label="Loading the watcher">
        <Skeleton className="h-6 w-48" />
        <Skeleton className="h-4 w-80" />
        <Skeleton className="h-32 w-full" />
      </div>
    );
  }
  if (watcher.isError) {
    return (
      <div className="space-y-4">
        <TriggerHeader crumb="Watchers" title="Watcher" />
        <ErrorState
          what="this watcher"
          error={watcher.error}
          onRetry={() => watcher.refetch()}
          retrying={watcher.isRefetching}
        />
      </div>
    );
  }
  return <Detail teamId={teamId} w={watcher.data} />;
}

function Detail({ teamId, w }: { teamId: string; w: Watcher }) {
  const qc = useQueryClient();
  const may = useTriggerRights(teamId, w);
  const [editing, setEditing] = useState<WatcherDraft | null>(null);
  const agent = useQuery({
    queryKey: ["agents", teamId, w.agent_id],
    queryFn: () => getAgent(teamId, w.agent_id as string),
    enabled: Boolean(w.agent_id) && !w.hub,
    staleTime: 60_000,
  });
  const { saved, fail, problem, setProblem, patch, confirm, takeOver, remove } = useTriggerActions({
    kind: "watcher",
    teamId,
    item: w,
    api: {
      update: updateWatcher,
      confirm: confirmWatcher,
      takeOver: takeOverWatcher,
      remove: deleteWatcher,
    },
    onEdited: () => setEditing(null),
  });
  const look = useMutation({
    mutationFn: () => checkWatcherNow(teamId, w.id),
    onSuccess: (next) => {
      saved(next, "Looking now: a change runs it");
      void qc.invalidateQueries({ queryKey: triggerKeys.history("watcher", teamId, w.id) });
    },
    onError: fail,
  });
  // The secret this page was given, this once: in this mutation alone, dropped when the page goes.
  const secret = useMutation({
    mutationFn: () => rollWatcherSecret(teamId, w.id),
    gcTime: 0,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: triggerKeys.one("watcher", teamId, w.id) });
      void qc.invalidateQueries({ queryKey: triggerKeys.lists("watcher", teamId) });
    },
    onError: fail,
  });

  const hook = w.source === "webhook";
  const paused = w.status === "paused";
  const shown =
    secret.data ??
    (takeOver.data?.secret ? { secret: takeOver.data.secret, url: takeOver.data.hook_url } : null);

  // An agent's webhook watcher waits for its secret rather than for a yes:
  // making the secret is what starts it.
  // Take over is schedule:manage alone; everything else needs schedule:write.
  const actions =
    may.write || may.takeOver ? (
      <>
        {w.status === "proposed" && may.drive ? (
          <Button size="sm" loading={confirm.isPending} onClick={() => confirm.mutate()}>
            Confirm
          </Button>
        ) : null}
        {w.status === "waiting_secret" && may.drive ? (
          <Button size="sm" loading={secret.isPending} onClick={() => secret.mutate()}>
            Generate secret
          </Button>
        ) : null}
        {paused && may.write ? (
          <Button
            size="sm"
            loading={patch.isPending}
            onClick={() => patch.mutate({ status: "active" })}
          >
            Resume
          </Button>
        ) : null}
        {w.status === "active" && may.write ? (
          <>
            {hook || !may.drive ? null : (
              <Button
                size="sm"
                variant="outline"
                loading={look.isPending}
                onClick={() => look.mutate()}
              >
                Look now
              </Button>
            )}
            <Button
              size="sm"
              variant="outline"
              loading={patch.isPending}
              onClick={() => patch.mutate({ status: "paused" })}
            >
              Pause
            </Button>
            {hook && may.drive ? (
              <Button
                size="sm"
                variant="ghost"
                loading={secret.isPending}
                onClick={() => secret.mutate()}
              >
                New secret
              </Button>
            ) : null}
          </>
        ) : null}
        {may.takeOver ? (
          <Button
            size="sm"
            variant="outline"
            loading={takeOver.isPending}
            onClick={() => takeOver.mutate()}
          >
            Take over
          </Button>
        ) : null}
        {may.drive && !editing ? (
          <Button
            size="sm"
            variant="ghost"
            onClick={() => setEditing(watcherDraftOf(w, agent.data?.name))}
          >
            Edit
          </Button>
        ) : null}
        {may.write ? (
          <DeleteTrigger
            name={w.name}
            kept={
              hook
                ? "Its address stops answering at once. Its conversation and runs are kept."
                : "It stops looking. Its conversation and runs are kept."
            }
            pending={remove.isPending}
            problem={remove.error?.message ?? null}
            onDelete={() => remove.mutate()}
          />
        ) : null}
      </>
    ) : null;

  const finding = watcherFinding(w, may.mine ?? true);
  return (
    <div className="space-y-6">
      <TriggerHeader
        crumb="Watchers"
        title={w.name}
        actions={actions}
        line={
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <StatusPill status={statusWord(w.status)} className="text-sm text-foreground" />
            <span aria-hidden>·</span>
            <span>watches {watchesSays(w)}</span>
          </span>
        }
      />
      {finding ? <p className="text-sm text-foreground">{finding}</p> : null}
      {shown ? (
        <div className="max-w-2xl">
          <SecretReveal
            url={shown.url ?? w.hook_url}
            secret={shown.secret}
            onDone={() => {
              secret.reset();
              takeOver.reset();
            }}
          />
        </div>
      ) : null}
      {w.waiting_change ? (
        <AskStrip
          says={w.waiting_change.says}
          since={w.waiting_change.since}
          canConfirm={may.drive}
          pending={confirm.isPending}
          onConfirm={() => confirm.mutate()}
        />
      ) : null}
      <RightsNote rights={may} noun="watcher" />

      {editing ? (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            const body = watcherUpdate(w, editing);
            if (typeof body === "string") return setProblem(body);
            if (Object.keys(body).length === 0) return setEditing(null);
            patch.mutate(body);
          }}
        >
          <WatcherForm
            teamId={teamId}
            draft={editing}
            set={(p) => setEditing((d) => (d ? { ...d, ...p } : d))}
            editing
          />
          <SaveBar status="Only what you changed is sent." problem={problem}>
            <Button
              type="button"
              variant="ghost"
              onClick={() => {
                setEditing(null);
                setProblem(null);
              }}
            >
              Cancel
            </Button>
            <Button type="submit" loading={patch.isPending}>
              Save
            </Button>
          </SaveBar>
        </form>
      ) : (
        <>
          <section aria-label="What it does" className="space-y-4">
            <p className="max-w-[75ch] text-sm whitespace-pre-wrap">{w.objective}</p>
            <KeyValues>
              {hook && w.hook_url ? (
                <KeyValue label="Address">
                  <CopyId value={w.hook_url} label="address" wrap />
                </KeyValue>
              ) : null}
              {w.url ? <KeyValue label="Looks at">{w.url}</KeyValue> : null}
              {w.selector ? (
                <KeyValue label="Only">
                  <span className="font-mono text-xs">{w.selector}</span>
                </KeyValue>
              ) : null}
              <KeyValue label="Cooldown">{lengthSays(w.cooldown_seconds)}</KeyValue>
              <KeyValue label="Runs">
                {w.hub || !w.agent_id ? "the hub" : (agent.data?.name ?? "an agent")}
              </KeyValue>
              <KeyValue label="Answers">
                {w.target.kind === "own"
                  ? "in its own conversation"
                  : (w.target.label ?? w.target.kind)}
                {" · "}
                <Link
                  to="/ui/sessions/$sessionId"
                  params={{ sessionId: w.session_id }}
                  className="inline-flex items-center gap-1 text-primary underline-offset-4 hover:underline"
                >
                  Open its conversation
                  <ArrowRight aria-hidden className="size-3" />
                </Link>
              </KeyValue>
              {w.next_check_at ? (
                <KeyValue label="Looks next">
                  <Time iso={w.next_check_at} />
                </KeyValue>
              ) : null}
            </KeyValues>
          </section>
          <Checks teamId={teamId} w={w} />
        </>
      )}
    </div>
  );
}

function Checks({ teamId, w }: { teamId: string; w: Watcher }) {
  const checks = useInfiniteQuery({
    queryKey: triggerKeys.history("watcher", teamId, w.id),
    queryFn: ({ pageParam, signal }) => listWatcherChecks(teamId, w.id, pageParam, signal),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
  });
  const rows = checks.data?.pages.flatMap((p) => p.items) ?? [];
  const hook = w.source === "webhook";
  return (
    <section aria-labelledby="checks" className="space-y-2">
      <h2 id="checks" className="text-base font-medium">
        {hook ? "Deliveries" : "Looks"}
      </h2>
      {checks.isPending ? (
        <Skeleton className="h-24 w-full" />
      ) : checks.isError ? (
        <ErrorState
          what="what it found"
          error={checks.error}
          onRetry={() => checks.refetch()}
          retrying={checks.isRefetching}
        />
      ) : rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {hook ? "Nothing has called it yet." : "It has not looked yet."}
        </p>
      ) : (
        <>
          <ul className="divide-y divide-rule">
            {rows.map((c) => {
              const o = checkSays(c.outcome);
              return (
                <li
                  key={`${c.checked_at}-${c.outcome}`}
                  className="grid grid-cols-[auto_auto_1fr] items-center gap-x-3 gap-y-0.5 px-3 py-2 text-sm md:grid-cols-[9rem_7rem_minmax(0,1fr)_auto]"
                >
                  <Time iso={c.checked_at} />
                  <StatusPill status={o.look} />
                  <span className="col-span-3 row-start-2 min-w-0 text-muted-foreground md:col-span-1 md:col-start-3 md:row-start-1">
                    {o.says}
                    {c.detail ? <span className="block truncate text-xs">{c.detail}</span> : null}
                  </span>
                  {c.run_id ? (
                    <Link
                      to="/ui/sessions/$sessionId"
                      params={{ sessionId: w.session_id }}
                      search={{ tab: "runs", run: c.run_id }}
                      className="justify-self-end text-xs text-primary underline-offset-4 hover:underline md:col-start-4 md:row-start-1"
                    >
                      Its run
                    </Link>
                  ) : null}
                </li>
              );
            })}
          </ul>
          <LoadMore
            hasMore={Boolean(checks.hasNextPage)}
            loading={checks.isFetchingNextPage}
            onClick={() => checks.fetchNextPage()}
            loadedLabel={`${rows.length} loaded`}
          />
        </>
      )}
    </section>
  );
}
