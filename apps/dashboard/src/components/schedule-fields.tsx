/**
 * The fields a schedule or watcher form shares: when it runs, with the next
 * three times as the rule is typed; the zone; and who runs it. Where it
 * answers is the place picker's.
 */
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { type RefObject, useEffect, useId, useMemo, useRef } from "react";

import { previewSchedule } from "@/api";
import { triggerKeys } from "@/api/scheduled";
import type { ScheduleWhen } from "@/api/types";
import { AgentField, useAgentsKnown } from "@/components/agent-picker";
import { Choice, Segments } from "@/components/choices";
import { Field } from "@/components/registry-bits";
import { Input } from "@/components/ui/input";
import {
  type AgentPick,
  type Unit as LengthUnit,
  NEEDS_AGENT,
  type ScheduleDraft,
  whenOf,
} from "@/lib/schedule-draft";
import { useSettled } from "@/lib/settle";
import { cn } from "@/lib/utils";
import { knownZone, timeBoth, zones } from "@/lib/when";

/** How long typing pauses before the brain is asked for the next times. */
const SETTLE_MS = 300;

export const UNITS: { value: LengthUnit; label: string }[] = [
  { value: "m", label: "minutes" },
  { value: "h", label: "hours" },
  { value: "d", label: "days" },
  { value: "w", label: "weeks" },
];

const PRESETS = [
  { rule: "0 9 * * 1-5", label: "Weekdays at 09:00" },
  { rule: "0 * * * *", label: "Every hour" },
  { rule: "0 9 * * 1", label: "Mondays at 09:00" },
];

/**
 * When a schedule runs: once, every so often, or on a cron rule, and under
 * it the next three times as the brain reads the rule. The preview is
 * advice: a rule it cannot read says why, and Create still asks the brain.
 */
export function WhenField({
  teamId,
  draft,
  set,
}: {
  teamId: string;
  draft: ScheduleDraft;
  set: (patch: Partial<ScheduleDraft>) => void;
}) {
  const id = useId();
  const when = whenOf(draft);
  // A rule is a new object each render, so it settles by what it says.
  const key = JSON.stringify([when, draft.zone]);
  const [asked, askedKey] = useSettled({ when, zone: draft.zone }, SETTLE_MS, key);
  const rule = typeof asked.when === "string" ? null : asked.when;
  const preview = useQuery({
    queryKey: triggerKeys.preview(teamId, askedKey),
    queryFn: ({ signal }) =>
      previewSchedule(teamId, { when: rule as ScheduleWhen, timezone: asked.zone }, signal),
    enabled: rule !== null && knownZone(asked.zone),
    placeholderData: keepPreviousData,
    staleTime: 60_000,
  });

  return (
    <div className="space-y-3">
      <Segments
        label="When it runs"
        value={draft.mode}
        options={[
          { value: "once", label: "Once" },
          { value: "repeat", label: "Repeat" },
          { value: "cron", label: "Cron rule" },
        ]}
        onChange={(mode) => set({ mode })}
      />
      {draft.mode === "once" ? (
        <div className="grid max-w-md gap-3 sm:grid-cols-2">
          <Field label="Day" htmlFor={`${id}-date`}>
            <Input
              id={`${id}-date`}
              type="date"
              value={draft.date}
              onChange={(e) => set({ date: e.target.value })}
            />
          </Field>
          <Field label="Time" htmlFor={`${id}-time`}>
            <Input
              id={`${id}-time`}
              type="time"
              value={draft.time}
              onChange={(e) => set({ time: e.target.value })}
            />
          </Field>
        </div>
      ) : draft.mode === "repeat" ? (
        <div className="flex max-w-md flex-wrap items-end gap-3">
          <Field label="Every" htmlFor={`${id}-every`}>
            <Input
              id={`${id}-every`}
              inputMode="numeric"
              autoComplete="off"
              className="w-24 tabular-nums"
              value={draft.every}
              onChange={(e) => set({ every: e.target.value })}
            />
          </Field>
          <div className="w-36">
            <Choice
              id={`${id}-unit`}
              aria-label="Unit"
              value={draft.unit}
              options={UNITS}
              onChange={(unit) => set({ unit })}
            />
          </div>
        </div>
      ) : (
        <div className="space-y-2">
          <Field
            label="Cron rule"
            htmlFor={`${id}-cron`}
            hint="Five fields: minute, hour, day of the month, month, day of the week."
          >
            <Input
              id={`${id}-cron`}
              className="max-w-xs font-mono"
              spellCheck={false}
              autoComplete="off"
              value={draft.cron}
              onChange={(e) => set({ cron: e.target.value })}
            />
          </Field>
          <fieldset className="flex flex-wrap gap-1.5">
            <legend className="sr-only">Common rules</legend>
            {PRESETS.map((p) => (
              <button
                key={p.rule}
                type="button"
                aria-pressed={draft.cron.trim() === p.rule}
                onClick={() => set({ cron: p.rule })}
                className="h-7 rounded-md px-2.5 text-xs text-muted-foreground shadow-[inset_0_0_0_1px_var(--color-rule)] transition-[color,transform] duration-(--dur-press) ease-out hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring active:scale-[0.97] aria-pressed:bg-surface aria-pressed:text-foreground motion-reduce:active:scale-100"
              >
                {p.label}
              </button>
            ))}
          </fieldset>
        </div>
      )}
      <NextTimes
        problem={typeof when === "string" ? when : preview.isError ? preview.error.message : null}
        times={preview.data?.upcoming ?? null}
        zone={preview.data?.timezone ?? draft.zone}
        stale={preview.isPlaceholderData || askedKey !== key}
      />
    </div>
  );
}

/** The next three times, in the reader's zone and the schedule's. It does not animate: it changes with every key. */
function NextTimes({
  problem,
  times,
  zone,
  stale,
}: {
  problem: string | null;
  times: string[] | null;
  zone: string;
  stale: boolean;
}) {
  return (
    <div aria-live="polite" className="rounded-md bg-surface px-3 py-2 text-sm">
      {problem ? (
        <p className="text-destructive">{problem}</p>
      ) : times === null ? (
        <p className="text-muted-foreground">Reading the rule…</p>
      ) : times.length === 0 ? (
        <p className="text-muted-foreground">It would not fire again.</p>
      ) : (
        <div className={cn(stale && "text-muted-foreground")}>
          <span className="text-xs text-muted-foreground">Next </span>
          {times.map((t, i) => {
            const { here, there } = timeBoth(t, zone);
            return (
              <span key={t} title={there ?? undefined}>
                {i > 0 ? ", " : ""}
                {here}
              </span>
            );
          })}
          {timeBoth(times[0] as string, zone).there ? (
            <p className="text-xs text-muted-foreground">Read in {zone}; shown in your own zone.</p>
          ) : null}
        </div>
      )}
    </div>
  );
}

/** The zone a rule is read in: any IANA name this browser knows. */
export function ZoneField({
  id,
  value,
  onChange,
  hint,
}: {
  id: string;
  value: string;
  onChange: (zone: string) => void;
  hint?: string;
}) {
  const listId = `${id}-zones`;
  const all = useMemo(() => zones(value), [value]);
  return (
    <Field
      label="Time zone"
      htmlFor={id}
      hint={hint}
      error={
        value && !knownZone(value) ? "Pick a zone from the list, such as Europe/London." : null
      }
    >
      <Input
        id={id}
        list={listId}
        className="max-w-xs"
        autoComplete="off"
        spellCheck={false}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <datalist id={listId}>
        {all.map((z) => (
          <option key={z} value={z} />
        ))}
      </datalist>
    </Field>
  );
}

/** The agent field of a form, held by the page that sends it. */
export type AgentFieldRef = RefObject<HTMLButtonElement | null>;

/** Puts the reader on the agent field, clear of the bar the save is on. */
export function focusAgentField(field: AgentFieldRef) {
  field.current?.focus({ preventScroll: true });
  field.current?.scrollIntoView?.({ block: "center" });
}

/**
 * The agent that runs a schedule or a watcher. None is chosen for the reader,
 * as a wrong one could run unnoticed for weeks, but for a team's only agent.
 */
export function ScheduleAgentField({
  teamId,
  noun,
  value,
  onChange,
  fieldRef,
  missing = false,
  first = false,
}: {
  teamId: string;
  noun: "schedule" | "watcher";
  value: AgentPick;
  onChange: (next: AgentPick) => void;
  fieldRef: AgentFieldRef;
  /** The form was sent without one. */
  missing?: boolean;
  /** It is why the form is open: the focus starts on it. */
  first?: boolean;
}) {
  const known = useAgentsKnown(teamId);
  const only = known.state === "some" ? known.only : null;
  const offered = useRef(false);
  useEffect(() => {
    if (!only || offered.current) return;
    offered.current = true;
    if (!value) onChange(only);
  }, [only, value, onChange]);

  const ready = known.state === "some";
  useEffect(() => {
    if (first && ready) focusAgentField(fieldRef);
  }, [first, ready, fieldRef]);

  return (
    <AgentField
      fieldRef={fieldRef}
      teamId={teamId}
      value={value}
      onChange={onChange}
      label="Agent"
      searchLabel="Agent"
      hint="It runs as you, with this agent's tools, and answers as its bot."
      none={`A ${noun} needs an agent to run it.`}
      problem={missing && !value ? NEEDS_AGENT : null}
    />
  );
}
