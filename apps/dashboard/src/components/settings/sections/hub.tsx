import { listAgents } from "@/api";
import { Picker } from "@/components/picker";
import { Section, type SectionProps } from "@/components/settings/section";
import { PICK_PAGE } from "@/lib/team-settings/catalogue";
import type { SettingsDraft } from "@/lib/team-settings/draft";

/** The agent that answers for the team where nothing names another. */
export function HubSection({
  teamId,
  draft,
  set,
  section,
}: {
  teamId: string;
  draft: SettingsDraft;
  set: (patch: Partial<SettingsDraft>) => void;
  section: SectionProps;
}) {
  return (
    <Section
      title="The hub"
      about="The hub answers what is asked of the team as a whole: a schedule or watcher with no agent of its own, and a run started without one. It answers it or hands the work to the agent best placed to. Channels and conversations are answered by the agent each names. Leave empty for the built-in orchestrator, which does this for you."
      {...section}
    >
      {draft.hub === null ? <p className="text-sm">The built-in orchestrator</p> : null}
      <Picker
        label="Hub"
        noun="agent"
        max={1}
        value={draft.hub ? [draft.hub] : []}
        onChange={(next) => set({ hub: next[0] ?? null })}
        search={(q) =>
          listAgents(teamId, null, { q, limit: PICK_PAGE }).then((page) => ({
            items: page.items.map((a) => ({ id: a.id, name: a.name })),
            more: Boolean(page.next_cursor),
          }))
        }
        searchKey={["agents", teamId]}
      />
    </Section>
  );
}
