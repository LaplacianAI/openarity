import type { RoomImage, TeamSettings, TeamSettingsRequest } from "@/api/types";
import type { SegmentOption } from "@/components/choices";
import type { SettingsDraft } from "@/lib/team-settings/draft";
import { mbOf } from "@/lib/team-settings/workspace";

/**
 * The least workspace memory the brain gives Standard, in MB. Kept in step
 * with the brain's sandbox.MinMemoryMBStandard, which refuses less.
 */
export const STANDARD_MIN_MB = 768;
/** The same floor as the page shows sizes, in GB. */
const STANDARD_MIN_GB = STANDARD_MIN_MB / 1024;

/** The images a team chooses from, as the page offers them. */
export const ROOM_IMAGES: readonly SegmentOption<RoomImage>[] = [
  { value: "lite", label: "Lite" },
  { value: "standard", label: "Standard" },
];

/**
 * The choices for a stored team. Own is offered only to a team that has it,
 * which may keep it or leave it for Lite or Standard; the page cannot yet
 * name a new image.
 */
export function roomImageChoices(
  stored: Pick<TeamSettings, "sandbox">,
): readonly SegmentOption<RoomImage>[] {
  return storedImage(stored) === "own"
    ? [...ROOM_IMAGES, { value: "own", label: "Own" }]
    : ROOM_IMAGES;
}

/** How a team names its own image, which this page cannot yet. */
export const SET_OWN_IMAGE = "oa teams settings set --own-image";

/** What each image has, said under the choice. */
export const ROOM_IMAGE_ABOUT: Record<RoomImage, string> = {
  lite: "Node, Python and uv. Starts fastest.",
  standard: `Lite plus a browser (Chromium), Go, and office tools for Word, Excel, PowerPoint and PDF. Needs a workspace of at least ${STANDARD_MIN_GB} GB.`,
  own: `Your team's own image, built from one of ours with your tools added. It is set with ${SET_OWN_IMAGE}, or through the API.`,
};

/** The draft fields the room image is decided from. */
export type RoomImageDraft = Pick<
  SettingsDraft,
  "sandbox" | "sandboxTemplate" | "roomImage" | "sizeCustom" | "sizeMemory"
>;

/** The image the team's rooms start from now; a brain that predates the choice runs lite. */
export function storedImage(stored: Pick<TeamSettings, "sandbox">): RoomImage {
  return stored.sandbox?.room_image ?? "lite";
}

/**
 * Whether a provider and template name an E2B template of the team's own,
 * which is then its rooms' image. A template left over on another provider
 * is not one.
 */
function ownTemplate(provider: string | undefined, template: string | null | undefined): boolean {
  return provider === "e2b" && (template ?? "").trim() !== "";
}

/** Whether the saved settings name a template of the team's own (see ownTemplate). */
export function storedOwnTemplate(stored: Pick<TeamSettings, "sandbox">): boolean {
  return ownTemplate(stored.sandbox?.provider, stored.sandbox?.template);
}

/** Whether the draft names a template of the team's own (see ownTemplate). */
export function hasOwnTemplate(d: Pick<SettingsDraft, "sandbox" | "sandboxTemplate">): boolean {
  return ownTemplate(d.sandbox, d.sandboxTemplate);
}

/** What the page shows of the room image, and what a save of the draft would do to it. */
export type RoomImageView = {
  /** An own E2B template is named, so the choice is off and the image is lite. */
  own: boolean;
  /** The image a save leaves. */
  image: RoomImage;
  /** Whether saving would start the team's existing rooms from another image. */
  replacesRooms: boolean;
};

export function roomImageView(d: RoomImageDraft, stored: TeamSettings): RoomImageView {
  const own = hasOwnTemplate(d);
  const image = own ? "lite" : d.roomImage;
  // A team that had no sandbox has no rooms to replace.
  const hadRooms = (stored.sandbox?.provider ?? "none") !== "none";
  return { own, image, replacesRooms: hadRooms && image !== storedImage(stored) };
}

/**
 * The image a Save sends, only when it changed: left out, the brain keeps the
 * one it holds. Standard on a workspace under its floor is refused here, in
 * the page's own units, before the brain refuses it.
 */
export function roomImageRequest(
  d: RoomImageDraft,
  stored: TeamSettings,
): Pick<NonNullable<TeamSettingsRequest["sandbox"]>, "room_image"> | string {
  const { image } = roomImageView(d, stored);
  if (image === "standard" && d.sizeCustom) {
    const memory = mbOf(d.sizeMemory);
    if (memory !== null && memory < STANDARD_MIN_MB) {
      return `The Standard room image needs a workspace of at least ${STANDARD_MIN_GB} GB of memory.`;
    }
  }
  return image === storedImage(stored) ? {} : { room_image: image };
}
