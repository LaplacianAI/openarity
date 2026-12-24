import { CompactionSection } from "@/components/settings/sections/compaction";
import { HandoversSection } from "@/components/settings/sections/handovers";
import { HubSection } from "@/components/settings/sections/hub";
import { ModelSection } from "@/components/settings/sections/model";
import { type SettingsFormProps, useSettingsDraft } from "@/components/settings/use-settings-draft";
import { LeaveGuard } from "@/components/unsaved";
import { compactionOf, compactionPatch } from "@/lib/team-settings/draft";

/** General: the model, the hub, hand-overs, and when a run compacts. */
export function GeneralForm({ teamId, stored, canWrite }: SettingsFormProps) {
  const s = useSettingsDraft(teamId, stored, canWrite, ["model", "hub", "handovers", "compaction"]);
  const compaction = s.bind("compaction");
  return (
    <div>
      <LeaveGuard dirty={s.anyDirty} what="the team settings" />
      <ModelSection {...s.bind("model")} />
      <HubSection teamId={teamId} {...s.bind("hub")} />
      <HandoversSection {...s.bind("handovers")} />
      <CompactionSection
        draft={compactionOf(compaction.draft)}
        onChange={(patch) => compaction.set(compactionPatch(patch))}
        section={compaction.section}
      />
    </div>
  );
}
