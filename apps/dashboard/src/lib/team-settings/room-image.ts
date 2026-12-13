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
  { value: "own", label: "Own" },
];

/** What each image has, said under the choice. */
export const ROOM_IMAGE_ABOUT: Record<RoomImage, string> = {
  lite: "Node, Python and uv. Starts fastest.",
  standard: `Lite plus a browser (Chromium), Go, and office tools for Word, Excel, PowerPoint and PDF. Needs a workspace of at least ${STANDARD_MIN_GB} GB.`,
  own: "Your team's own image: one of ours, with the programs your skills call added.",
};

/**
 * The longest image reference the brain keeps. The brain counts 255 bytes; a
 * reference that passes the form is ASCII, where a byte is a character, so
 * the page counts characters, with ownImageLength.
 */
export const OWN_IMAGE_MAX_CHARS = 255;
/** Past this many characters the field shows how many are used, before the limit is near. */
export const OWN_IMAGE_COUNT_FROM = 200;

/**
 * An image reference as the brain takes one, kept in step with its
 * ownImageRef: an optional registry host and port, a lowercase path, then a
 * tag, a digest, or both. It must stay ASCII-only: ownImageProblem counts
 * characters against the brain's limit in bytes, which agree only for ASCII.
 */
const OWN_IMAGE_REF = new RegExp(
  "^" +
    "(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*(?::[0-9]{1,5})?/)?" +
    "[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*" +
    "(?::[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?" +
    "(?:@sha256:[a-f0-9]{64})?$",
);

/** How long a typed reference is, as the page counts it: characters, once trimmed. */
export function ownImageLength(typed: string): number {
  return [...typed.trim()].length;
}

/** What is wrong with a typed reference, or null; an empty one is said on Save. */
export function ownImageProblem(typed: string): string | null {
  const ref = typed.trim();
  if (ref === "") return null;
  // The form first: past it a reference is ASCII, so its characters are the brain's bytes.
  if (!OWN_IMAGE_REF.test(ref)) {
    return "This is not an image reference. Write it as Docker does, such as ghcr.io/acme/room:1, in lowercase.";
  }
  if (ownImageLength(ref) > OWN_IMAGE_MAX_CHARS) {
    return `An image reference is at most ${OWN_IMAGE_MAX_CHARS} characters.`;
  }
  return null;
}

/** The draft fields the room image is decided from. */
export type RoomImageDraft = Pick<
  SettingsDraft,
  "sandbox" | "sandboxTemplate" | "roomImage" | "ownImage" | "sizeCustom" | "sizeMemory"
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
  /** Whether saving clears the team's own image, for one of ours or a template. */
  leavesOwn: boolean;
};

/** The reference the brain holds, or "" for a team not on its own image. */
function storedRef(stored: TeamSettings): string {
  return stored.sandbox?.own_image ?? "";
}

export function roomImageView(d: RoomImageDraft, stored: TeamSettings): RoomImageView {
  const own = hasOwnTemplate(d);
  const image = own ? "lite" : d.roomImage;
  // A team that had no sandbox has no rooms to replace.
  const hadRooms = (stored.sandbox?.provider ?? "none") !== "none";
  // A new reference is a new image, as much as another choice is.
  const newRef = image === "own" && d.ownImage.trim() !== storedRef(stored);
  return {
    own,
    image,
    replacesRooms: hadRooms && (image !== storedImage(stored) || newRef),
    leavesOwn: storedImage(stored) === "own" && image !== "own",
  };
}

/**
 * The image a Save sends, only when it changed: left out, the brain keeps the
 * one it holds. Standard on a workspace under its floor is refused here, in
 * the page's own units, before the brain refuses it.
 */
export function roomImageRequest(
  d: RoomImageDraft,
  stored: TeamSettings,
): Pick<NonNullable<TeamSettingsRequest["sandbox"]>, "room_image" | "own_image"> | string {
  const { image } = roomImageView(d, stored);
  if (image === "standard" && d.sizeCustom) {
    const memory = mbOf(d.sizeMemory);
    if (memory !== null && memory < STANDARD_MIN_MB) {
      return `The Standard room image needs a workspace of at least ${STANDARD_MIN_GB} GB of memory.`;
    }
  }
  const out: Pick<
    NonNullable<TeamSettingsRequest["sandbox"]>,
    "room_image" | "own_image"
  > = image === storedImage(stored) ? {} : { room_image: image };
  if (image !== "own") return out;
  // Own goes with its reference: the one typed, sent only when it is new,
  // so a save that leaves it alone never undoes another tab's change.
  const ref = d.ownImage.trim();
  if (ref === "") return "Name your own image, such as ghcr.io/acme/room:1.";
  const problem = ownImageProblem(ref);
  if (problem) return problem;
  if (ref !== storedRef(stored)) out.own_image = ref;
  return out;
}
