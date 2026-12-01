import type { RoomImage, TeamSettings, TeamSettingsRequest } from "@/api/types";
import { mbOf } from "@/lib/team-settings/workspace";

/** The images a team chooses from, as the page offers them. */
export const ROOM_IMAGES = [
  { value: "lite", label: "Lite" },
  { value: "standard", label: "Standard" },
] as const satisfies readonly { value: RoomImage; label: string }[];

/** What each image has, said under the choice. */
export const ROOM_IMAGE_ABOUT: Record<RoomImage, string> = {
  lite: "Node, Python and uv. Starts fastest.",
  standard:
    "Lite plus a browser (Chromium) and office tools for Word, Excel, PowerPoint and PDF. Needs a workspace of at least 0.75 GB.",
};

/** The least workspace memory the brain gives Standard, in MB. */
export const STANDARD_MIN_MB = 768;

/** The image the team's rooms start from now; a brain that predates the choice runs lite. */
export function storedImage(stored: TeamSettings): RoomImage {
  return stored.sandbox?.room_image ?? "lite";
}

/** Whether the draft names a template of the team's own, which is its rooms' image. */
export function ownTemplate(d: { sandbox: string; sandboxTemplate: string }): boolean {
  return d.sandbox === "e2b" && d.sandboxTemplate.trim() !== "";
}

/** The image a save leaves: an own E2B template keeps the team on lite. */
export function effectiveImage(d: {
  sandbox: string;
  sandboxTemplate: string;
  roomImage: RoomImage;
}): RoomImage {
  return ownTemplate(d) ? "lite" : d.roomImage;
}

/** Whether saving would start the team's rooms from another image. */
export function imageChanged(
  d: { sandbox: string; sandboxTemplate: string; roomImage: RoomImage },
  stored: TeamSettings,
): boolean {
  return effectiveImage(d) !== storedImage(stored);
}

/**
 * The image a Save sends, only when it changed: left out, the brain keeps the
 * one it holds. Standard on a workspace under its floor is refused here, in
 * the page's own units, before the brain refuses it.
 */
export function roomImageRequest(
  d: {
    sandbox: string;
    sandboxTemplate: string;
    roomImage: RoomImage;
    sizeCustom: boolean;
    sizeMemory: string;
  },
  stored: TeamSettings,
): Pick<NonNullable<TeamSettingsRequest["sandbox"]>, "room_image"> | string {
  const image = effectiveImage(d);
  if (image === "standard" && d.sizeCustom) {
    const memory = mbOf(d.sizeMemory);
    if (memory !== null && memory < STANDARD_MIN_MB) {
      return "The Standard room image needs a workspace of at least 0.75 GB of memory.";
    }
  }
  return image === storedImage(stored) ? {} : { room_image: image };
}
