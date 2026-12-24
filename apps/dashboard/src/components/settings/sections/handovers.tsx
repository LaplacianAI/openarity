import { Minus, Plus } from "lucide-react";

import { Field } from "@/components/registry-bits";
import { Section, type SectionProps } from "@/components/settings/section";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { SwitchField } from "@/components/ui/switch";
import { HANDOVERS } from "@/lib/handovers";
import { type SettingsDraft, wholeNumber } from "@/lib/team-settings/draft";

const MOST = "settings-max-handovers";

/** Whether an agent may hand work to another in the same conversation, and how many times in a row. */
export function HandoversSection({
  draft,
  set,
  section,
}: {
  draft: SettingsDraft;
  set: (patch: Partial<SettingsDraft>) => void;
  section: SectionProps;
}) {
  const n = wholeNumber(draft.maxHandovers);
  const step = (by: number) =>
    set({
      maxHandovers: String(Math.min(HANDOVERS.max, Math.max(HANDOVERS.min, (n ?? 0) + by))),
    });
  return (
    <Section
      title="Hand-overs"
      about="An agent can hand work to another agent of the team in the same conversation."
      {...section}
    >
      <SwitchField
        label="Agents may hand work over"
        description="Off: naming another agent only mentions it."
        checked={draft.handovers}
        onCheckedChange={(handovers) => set({ handovers })}
      />
      {draft.handovers ? (
        <Field
          label="Hand-overs per chain"
          htmlFor={MOST}
          hint={`${HANDOVERS.min} to ${HANDOVERS.max}. A chain already at work keeps its limit.`}
        >
          <Stepper
            id={MOST}
            value={draft.maxHandovers}
            onChange={(maxHandovers) => set({ maxHandovers })}
            fewer={n === null || n > HANDOVERS.min ? () => step(-1) : null}
            more={n === null || n < HANDOVERS.max ? () => step(1) : null}
          />
        </Field>
      ) : null}
    </Section>
  );
}

/** A small count: typed, or one at a time. The aria props Field joins to it land on the input. */
function Stepper({
  onChange,
  fewer,
  more,
  ...input
}: {
  id: string;
  value: string;
  onChange: (value: string) => void;
  /** Null at the fewest. */
  fewer: (() => void) | null;
  /** Null at the most. */
  more: (() => void) | null;
  "aria-invalid"?: boolean;
  "aria-describedby"?: string;
}) {
  return (
    <div className="flex items-center gap-1.5">
      <Button
        type="button"
        variant="outline"
        size="icon"
        className="max-md:size-11"
        aria-label="One fewer"
        disabled={!fewer}
        onClick={() => fewer?.()}
      >
        <Minus aria-hidden />
      </Button>
      <Input
        {...input}
        inputMode="numeric"
        autoComplete="off"
        className="w-16 text-center max-md:h-11 tabular-nums"
        onChange={(e) => onChange(e.target.value)}
      />
      <Button
        type="button"
        variant="outline"
        size="icon"
        className="max-md:size-11"
        aria-label="One more"
        disabled={!more}
        onClick={() => more?.()}
      >
        <Plus aria-hidden />
      </Button>
    </div>
  );
}
