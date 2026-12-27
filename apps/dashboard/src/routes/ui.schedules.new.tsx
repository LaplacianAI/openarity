import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useRef, useState } from "react";
import { toast } from "sonner";

import { createSchedule, getScheduleSettings } from "@/api";
import { usePermissions } from "@/api/permissions";
import { triggerKeys, WRITE_SCHEDULES } from "@/api/scheduled";
import { useCurrentTeam } from "@/api/session";
import type { CreateScheduleRequest } from "@/api/types";
import { ReadOnlyNote } from "@/components/registry-bits";
import { focusAgentField } from "@/components/schedule-fields";
import { ScheduleForm } from "@/components/schedule-form";
import { FormLoading, TriggerHeader } from "@/components/schedule-page";
import { Button } from "@/components/ui/button";
import { EmptyState } from "@/components/ui-bits";
import { LeaveGuard, SaveBar } from "@/components/unsaved";
import {
  emptyScheduleDraft,
  NEEDS_AGENT,
  type ScheduleDraft,
  scheduleRequest,
  stillWrong,
} from "@/lib/schedule-draft";
import { readerZone, timeBoth } from "@/lib/when";

export const Route = createFileRoute("/ui/schedules/new")({
  component: NewSchedule,
});

function NewSchedule() {
  const { teamId } = useCurrentTeam();
  const perms = usePermissions(teamId);
  const settings = useQuery({
    queryKey: triggerKeys.settings(teamId),
    queryFn: ({ signal }) => getScheduleSettings(teamId as string, signal),
    enabled: Boolean(teamId),
  });
  return (
    <div className="space-y-6">
      <TriggerHeader
        crumb="Schedules"
        title="New schedule"
        line="It runs as you, and starts at once."
      />
      {!teamId ? (
        <EmptyState title="No team" body="Join or create a team to schedule its agents." />
      ) : perms.isPending || settings.isPending ? (
        <FormLoading what="the form" />
      ) : !perms.can(WRITE_SCHEDULES) ? (
        <ReadOnlyNote permission={WRITE_SCHEDULES} what="schedules" />
      ) : (
        <>
          {settings.isError ? (
            <p role="status" className="text-sm text-muted-foreground">
              The team's time zone could not be read, so the form starts in yours, {readerZone()}.
              Change it below if the schedule should keep another.
            </p>
          ) : null}
          <ScheduleMaker teamId={teamId} zone={settings.data?.timezone ?? readerZone()} />
        </>
      )}
    </div>
  );
}

function ScheduleMaker({ teamId, zone }: { teamId: string; zone: string }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const empty = emptyScheduleDraft(zone);
  const [draft, setDraft] = useState<ScheduleDraft>(empty);
  const agentField = useRef<HTMLButtonElement>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const unsaved = useRef(false);
  unsaved.current = draft.name !== "" || draft.objective !== "";

  const create = useMutation({
    mutationFn: (body: CreateScheduleRequest) => createSchedule(teamId, body),
    onSuccess: async (s) => {
      unsaved.current = false;
      qc.setQueryData(triggerKeys.one("schedule", teamId, s.id), s);
      void qc.invalidateQueries({ queryKey: triggerKeys.lists("schedule", teamId) });
      const next = s.next_fire_at ? ` · next ${timeBoth(s.next_fire_at, s.timezone).here}` : "";
      toast.success(`Made ${s.name}${next}`);
      await navigate({ to: "/ui/schedules/$scheduleId", params: { scheduleId: s.id } });
    },
    onError: (err: Error) => setProblem(err.message),
  });

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        const body = scheduleRequest(draft);
        if (typeof body === "string") {
          setProblem(body);
          if (body === NEEDS_AGENT) focusAgentField(agentField);
          return;
        }
        setProblem(null);
        create.mutate(body);
      }}
    >
      <ScheduleForm
        teamId={teamId}
        draft={draft}
        set={(patch) => setDraft((d) => ({ ...d, ...patch }))}
        agentField={agentField}
        noAgent={problem === NEEDS_AGENT}
      />
      <SaveBar
        status="It starts as soon as it is made. Pause it any time."
        problem={stillWrong(problem, draft.agent)}
      >
        <Button
          type="button"
          variant="ghost"
          onClick={() => void navigate({ to: "/ui/schedules" })}
        >
          Cancel
        </Button>
        <Button type="submit" loading={create.isPending}>
          Make schedule
        </Button>
      </SaveBar>
      <LeaveGuard dirty={() => unsaved.current} what="this schedule" />
    </form>
  );
}
