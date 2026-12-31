import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { useRef, useState } from "react";
import { toast } from "sonner";

import {
  confirmSchedule,
  deleteSchedule,
  getSchedule,
  listScheduleFires,
  runSchedule,
  takeOverSchedule,
  updateSchedule,
} from "@/api";
import { nextCursorOf } from "@/api/client";
import { triggerKeys } from "@/api/scheduled";
import { useCurrentTeam } from "@/api/session";
import type { Schedule } from "@/api/types";
import { KeyValue, KeyValues, Time } from "@/components/facts";
import { focusAgentField } from "@/components/schedule-fields";
import { ScheduleForm } from "@/components/schedule-form";
import {
  AskStrip,
  ChooseAgent,
  RightsNote,
  TriggerActions,
  TriggerHeader,
} from "@/components/schedule-page";
import { ErrorState } from "@/components/states";
import { StatusPill } from "@/components/status";
import { TriggerAnswers } from "@/components/trigger-answers";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { LoadMore } from "@/components/ui-bits";
import { SaveBar } from "@/components/unsaved";
import {
  NEEDS_AGENT,
  resumesWithAgent,
  type ScheduleDraft,
  scheduleDraftOf,
  scheduleUpdate,
  stillWrong,
} from "@/lib/schedule-draft";
import { fireSays, lateSays, needsAgent, scheduleFinding, statusWord } from "@/lib/schedules";
import { useInChat, useSeenHere, useTriggerActions, useTriggerRights } from "@/lib/trigger-actions";
import { timeBoth, whenSays } from "@/lib/when";

export const Route = createFileRoute("/ui/schedules/$scheduleId")({
  component: ScheduleScreen,
});

function ScheduleScreen() {
  const { scheduleId } = Route.useParams();
  const { teamId } = useCurrentTeam();
  const schedule = useQuery({
    queryKey: triggerKeys.one("schedule", teamId, scheduleId),
    queryFn: ({ signal }) => getSchedule(teamId as string, scheduleId, signal),
    enabled: Boolean(teamId),
  });

  if (!teamId || schedule.isPending) {
    return (
      <div className="space-y-4" role="status" aria-label="Loading the schedule">
        <Skeleton className="h-6 w-48" />
        <Skeleton className="h-4 w-80" />
        <Skeleton className="h-32 w-full" />
      </div>
    );
  }
  if (schedule.isError) {
    return (
      <div className="space-y-4">
        <TriggerHeader crumb="Schedules" title="Schedule" />
        <ErrorState
          what="this schedule"
          error={schedule.error}
          onRetry={() => schedule.refetch()}
          retrying={schedule.isRefetching}
        />
      </div>
    );
  }
  // Keyed: another schedule is another page, which reads its own news.
  return <Detail key={schedule.data.id} teamId={teamId} s={schedule.data} />;
}

function Detail({ teamId, s }: { teamId: string; s: Schedule }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const may = useTriggerRights(teamId, s);
  const inChat = useInChat(teamId, s);
  const [editing, setEditing] = useState<ScheduleDraft | null>(null);
  const agentField = useRef<HTMLButtonElement>(null);
  const { fail, problem, setProblem, patch, confirm, acts } = useTriggerActions({
    kind: "schedule",
    teamId,
    item: s,
    api: {
      update: updateSchedule,
      confirm: confirmSchedule,
      takeOver: takeOverSchedule,
      remove: deleteSchedule,
    },
    rights: may,
    onEdited: () => setEditing(null),
  });
  const run = useMutation({
    mutationFn: () => runSchedule(teamId, s.id),
    onSuccess: () => {
      toast.success("Running", {
        action: {
          label: inChat ? "Open the chat" : "Open its conversation",
          onClick: () =>
            void navigate({ to: "/ui/sessions/$sessionId", params: { sessionId: s.session_id } }),
        },
      });
      void qc.invalidateQueries({ queryKey: triggerKeys.history("schedule", teamId, s.id) });
    },
    onError: fail,
  });

  // Without an agent nothing starts it, so what would is not offered, but the way to choose one.
  const runnable = Boolean(s.agent_id);
  // One on a device is begun there alone.
  const onDevice = s.target.kind === "device";
  const edit = () => setEditing(scheduleDraftOf(s));
  const actions = (
    <TriggerActions
      rights={may}
      status={s.status}
      runnable={runnable}
      first={
        needsAgent(s) && may.drive && !editing ? (
          <ChooseAgent onClick={edit} />
        ) : runnable && s.status === "proposed" && may.drive ? (
          <Button size="sm" loading={confirm.isPending} onClick={() => confirm.mutate()}>
            Confirm
          </Button>
        ) : null
      }
      whileActive={
        may.drive && runnable && !onDevice ? (
          <Button size="sm" variant="outline" loading={run.isPending} onClick={() => run.mutate()}>
            Run now
          </Button>
        ) : null
      }
      edit={
        may.drive && runnable && !editing && s.status !== "done" ? (
          <Button size="sm" variant="ghost" onClick={edit}>
            Edit
          </Button>
        ) : null
      }
      acts={acts}
      deleting={{
        name: s.name,
        kept: "It stops firing. Its conversation and its runs are kept.",
      }}
    />
  );

  const finding = scheduleFinding(s, may.mine);
  return (
    <div className="space-y-6">
      <TriggerHeader
        crumb="Schedules"
        title={s.name}
        actions={actions}
        line={
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <StatusPill status={statusWord(s.status)} className="text-sm text-foreground" />
            <span aria-hidden>·</span>
            <span>{whenSays(s.when, s.timezone)}</span>
            <span aria-hidden>·</span>
            <span>in {s.timezone}</span>
          </span>
        }
      />
      {finding ? <p className="text-sm text-foreground">{finding}</p> : null}
      {s.waiting_change ? (
        <AskStrip
          says={s.waiting_change.says}
          since={s.waiting_change.since}
          canConfirm={may.drive}
          pending={confirm.isPending}
          onConfirm={() => confirm.mutate()}
        />
      ) : null}
      <RightsNote rights={may} noun="schedule" />

      {editing ? (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            const body = scheduleUpdate(s, editing);
            if (typeof body === "string") {
              setProblem(body);
              if (body === NEEDS_AGENT) focusAgentField(agentField);
              return;
            }
            if (Object.keys(body).length === 0) return setEditing(null);
            patch.mutate(body);
          }}
        >
          <ScheduleForm
            teamId={teamId}
            draft={editing}
            set={(p) => setEditing((d) => (d ? { ...d, ...p } : d))}
            editing
            agentField={agentField}
            noAgent={problem === NEEDS_AGENT}
          />
          <SaveBar
            status={
              resumesWithAgent(s) ? "Saving it starts it again." : "Only what you changed is sent."
            }
            problem={stillWrong(problem, editing.agent)}
          >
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
              {resumesWithAgent(s) ? "Save and resume" : "Save"}
            </Button>
          </SaveBar>
        </form>
      ) : (
        <>
          <section aria-label="What it does" className="space-y-4">
            <p className="max-w-[75ch] text-sm whitespace-pre-wrap">{s.objective}</p>
            <KeyValues>
              <KeyValue label="Runs">
                {s.agent_id ? (s.agent_name ?? "an agent") : "No agent"}
              </KeyValue>
              <TriggerAnswers item={s} inChat={inChat} />
              {s.upcoming.length > 0 ? (
                <KeyValue label="Next">
                  {s.upcoming.map((t, i) => {
                    const { here, there } = timeBoth(t, s.timezone);
                    return (
                      <span key={t} title={there ?? undefined}>
                        {i > 0 ? ", " : ""}
                        {here}
                      </span>
                    );
                  })}
                </KeyValue>
              ) : null}
              {s.last_fired_at ? (
                <KeyValue label="Last">
                  {s.last_outcome ? `${fireSays(s.last_outcome, inChat, onDevice).says}, ` : ""}
                  <Time iso={s.last_fired_at} />
                </KeyValue>
              ) : null}
            </KeyValues>
          </section>
          <Fires teamId={teamId} s={s} inChat={inChat} />
        </>
      )}
    </div>
  );
}

function Fires({ teamId, s, inChat }: { teamId: string; s: Schedule; inChat: boolean }) {
  const fires = useInfiniteQuery({
    queryKey: triggerKeys.history("schedule", teamId, s.id),
    queryFn: ({ pageParam, signal }) => listScheduleFires(teamId, s.id, pageParam, signal),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
  });
  const rows = fires.data?.pages.flatMap((p) => p.items) ?? [];
  useSeenHere(
    teamId,
    "schedule",
    s.id,
    rows.map((f) => f.fired_at),
  );
  return (
    <section aria-labelledby="fires" className="space-y-2">
      <h2 id="fires" className="text-base font-medium">
        Fires
      </h2>
      {fires.isPending ? (
        <Skeleton className="h-24 w-full" />
      ) : fires.isError ? (
        <ErrorState
          what="its fires"
          error={fires.error}
          onRetry={() => fires.refetch()}
          retrying={fires.isRefetching}
        />
      ) : rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">It has not fired yet.</p>
      ) : (
        <>
          <ul className="divide-y divide-rule">
            {rows.map((f) => {
              const o = fireSays(f.outcome, inChat, s.target.kind === "device");
              const { here, there } = timeBoth(f.scheduled_for, s.timezone);
              return (
                <li
                  key={`${f.scheduled_for}-${f.fired_at}`}
                  className="grid grid-cols-[auto_auto_1fr] items-center gap-x-3 gap-y-0.5 px-3 py-2 text-sm md:grid-cols-[9rem_7rem_minmax(0,1fr)_auto]"
                >
                  <span className="tabular-nums" title={there ?? undefined}>
                    {here}
                  </span>
                  <StatusPill status={o.look} />
                  <span className="col-span-3 row-start-2 min-w-0 text-muted-foreground md:col-span-1 md:col-start-3 md:row-start-1">
                    {o.says}
                    {lateSays(f)}
                  </span>
                  {f.run_id ? (
                    <Link
                      to="/ui/sessions/$sessionId"
                      params={{ sessionId: s.session_id }}
                      search={{ tab: "runs", run: f.run_id }}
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
            hasMore={Boolean(fires.hasNextPage)}
            loading={fires.isFetchingNextPage}
            onClick={() => fires.fetchNextPage()}
            loadedLabel={`${rows.length} fire${rows.length === 1 ? "" : "s"} loaded`}
          />
        </>
      )}
    </section>
  );
}
