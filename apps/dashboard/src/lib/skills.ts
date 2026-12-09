import type { SkillUpload } from "@/api";
import type { BuiltinSkill, ListedSkill, SkillSource, TeamSettings } from "@/api/types";
import { count } from "@/lib/runs";
import { storedImage, storedOwnTemplate } from "@/lib/team-settings/room-image";

/**
 * What a folder picker hands back, turned into what the brain reads: each
 * file under the path it sits at. A .git directory is left out — a cloned
 * skill carries hundreds of objects, and the brain would refuse the upload
 * for having more files than a skill may.
 */
export function folderUpload(files: FileList | File[]): SkillUpload {
  const picked = Array.from(files)
    .map((file) => ({ path: file.webkitRelativePath || file.name, file }))
    .filter(({ path }) => !path.split("/").includes(".git"));
  return { files: picked };
}

/** Where a skill came from, as a person would say it. */
export function sourceWords(source: SkillSource): string {
  switch (source) {
    case "github":
      return "GitHub";
    case "url":
      return "Zip from a link";
    case "builtin":
      return "Built in";
    case "upload":
      return "Uploaded";
    default:
      // A source a newer brain knows and this dashboard does not.
      return "Other source";
  }
}

/** Who holds it: "3 agents", or "No agent", which is what is worth noticing. */
export function heldBy(s: ListedSkill): string {
  return s.agent_count === 0 ? "No agent" : count(s.agent_count, "agent");
}

/** What a built-in skill offers this team: to be added, in already, or blocked by its own skill of that name. */
export type BuiltinOffer = "add" | "added" | "taken";

/** What a built-in skill offers, given every one of the team's skills. */
export function builtinOffer(b: BuiltinSkill, team: ListedSkill[]): BuiltinOffer {
  const same = team.find((s) => s.name === b.name);
  if (!same) return "add";
  return same.source === "builtin" ? "added" : "taken";
}

/** What the team's rooms lack to run a built-in skill's scripts. */
export type BuiltinNeed = "sandbox" | "standard";

/**
 * What the team's rooms lack, or null. Nothing is said until the settings
 * are read, nor for an E2B template or an image of the team's own, which is
 * its rooms' image and may well hold the tools.
 */
export function builtinNeeds(settings: TeamSettings | undefined): BuiltinNeed | null {
  if (!settings) return null;
  if ((settings.sandbox?.provider ?? "none") === "none") return "sandbox";
  if (storedOwnTemplate(settings) || storedImage(settings) === "own") return null;
  return storedImage(settings) === "standard" ? null : "standard";
}
