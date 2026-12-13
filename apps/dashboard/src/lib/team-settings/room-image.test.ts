import { describe, expect, it } from "vitest";

import type { RoomImage, SandboxProvider, TeamSettings } from "@/api/types";
import {
  hasOwnTemplate,
  ownImageLength,
  ownImageProblem,
  ROOM_IMAGE_ABOUT,
  ROOM_IMAGES,
  type RoomImageDraft,
  roomImageRequest,
  roomImageView,
  storedImage,
} from "@/lib/team-settings/room-image";

/** A stored team on a provider, with the image the brain says it has. */
function stored(provider: SandboxProvider, room_image?: RoomImage): Pick<TeamSettings, "sandbox"> {
  return { sandbox: { provider, url: null, key_set: provider !== "none", room_image } };
}

const asSettings = (s: Pick<TeamSettings, "sandbox">) => s as TeamSettings;

const draft = (patch: Partial<RoomImageDraft> = {}): RoomImageDraft => ({
  sandbox: "sandboxd",
  sandboxTemplate: "",
  roomImage: "lite",
  ownImage: "",
  sizeCustom: false,
  sizeMemory: "2",
  ...patch,
});

describe("storedImage", () => {
  it("reads a brain that predates the choice as lite", () => {
    expect(storedImage(stored("sandboxd"))).toBe("lite");
    expect(storedImage({} as Pick<TeamSettings, "sandbox">)).toBe("lite");
  });

  it("reads the image the brain holds", () => {
    expect(storedImage(stored("sandboxd", "standard"))).toBe("standard");
  });
});

describe("hasOwnTemplate", () => {
  it("is an E2B team naming a template, trimmed", () => {
    expect(hasOwnTemplate({ sandbox: "e2b", sandboxTemplate: " acme/ours " })).toBe(true);
    expect(hasOwnTemplate({ sandbox: "e2b", sandboxTemplate: "  " })).toBe(false);
  });

  it("is never another provider's, whatever was typed", () => {
    expect(hasOwnTemplate({ sandbox: "daytona", sandboxTemplate: "acme/ours" })).toBe(false);
  });
});

describe("roomImageView", () => {
  it("keeps an own template's team on lite, with the choice off", () => {
    const view = roomImageView(
      draft({ sandbox: "e2b", sandboxTemplate: "acme/ours", roomImage: "standard" }),
      asSettings(stored("e2b")),
    );
    expect(view).toEqual({ own: true, image: "lite", replacesRooms: false, leavesOwn: false });
  });

  it("replaces rooms only when the image a save leaves differs", () => {
    expect(roomImageView(draft(), asSettings(stored("sandboxd"))).replacesRooms).toBe(false);
    expect(
      roomImageView(draft({ roomImage: "standard" }), asSettings(stored("sandboxd"))).replacesRooms,
    ).toBe(true);
    expect(
      roomImageView(draft({ roomImage: "standard" }), asSettings(stored("sandboxd", "standard")))
        .replacesRooms,
    ).toBe(false);
  });

  // A team that had no sandbox has no rooms to replace.
  it("replaces nothing for a team that had no sandbox", () => {
    expect(
      roomImageView(draft({ roomImage: "standard" }), asSettings(stored("none"))).replacesRooms,
    ).toBe(false);
  });
});

describe("roomImageRequest", () => {
  const standard = (sizeMemory: string, sizeCustom = true) =>
    roomImageRequest(
      draft({ roomImage: "standard", sizeCustom, sizeMemory }),
      asSettings(stored("sandboxd")),
    );

  it("refuses Standard under its floor on a custom size", () => {
    expect(standard("0.7")).toMatch(/at least 0\.75 GB/);
  });

  it("takes Standard at its floor", () => {
    expect(standard("0.75")).toEqual({ room_image: "standard" });
  });

  it("leaves the provider's own size to the provider", () => {
    expect(standard("0.5", false)).toEqual({ room_image: "standard" });
  });

  it("never holds lite to the floor, and sends nothing unchanged", () => {
    expect(
      roomImageRequest(
        draft({ sizeCustom: true, sizeMemory: "0.25" }),
        asSettings(stored("sandboxd")),
      ),
    ).toEqual({});
  });
});

describe("an own image", () => {
  const REF = "ghcr.io/acme/rooms:1";
  const own = asSettings({
    sandbox: { provider: "sandboxd", url: null, key_set: true, room_image: "own", own_image: REF },
  });
  const lite = asSettings(stored("sandboxd", "lite"));

  it("is offered to every team, with words for every image", () => {
    expect(ROOM_IMAGES.map((c) => c.value)).toEqual(["lite", "standard", "own"]);
    for (const image of ["lite", "standard", "own"] as const) {
      expect(ROOM_IMAGE_ABOUT[image]).toMatch(/\S/);
    }
  });

  it("is chosen with its reference, trimmed", () => {
    expect(roomImageRequest(draft({ roomImage: "own", ownImage: ` ${REF} ` }), lite)).toEqual({
      room_image: "own",
      own_image: REF,
    });
  });

  it("needs a reference to be chosen, and says so before the brain does", () => {
    expect(roomImageRequest(draft({ roomImage: "own", ownImage: "  " }), lite)).toMatch(
      /Name your own image/,
    );
    expect(roomImageRequest(draft({ roomImage: "own", ownImage: "Not A Ref" }), lite)).toMatch(
      /not an image reference/,
    );
  });

  it("sends nothing while it and its reference stay as they are", () => {
    expect(roomImageRequest(draft({ roomImage: "own", ownImage: REF }), own)).toEqual({});
    expect(roomImageView(draft({ roomImage: "own", ownImage: REF }), own).replacesRooms).toBe(
      false,
    );
  });

  it("sends a new reference alone, which replaces the rooms", () => {
    const d = draft({ roomImage: "own", ownImage: "ghcr.io/acme/rooms:2" });
    expect(roomImageRequest(d, own)).toEqual({ own_image: "ghcr.io/acme/rooms:2" });
    expect(roomImageView(d, own).replacesRooms).toBe(true);
  });

  it("is left by choosing one of ours, which clears it and replaces the rooms", () => {
    const d = draft({ roomImage: "lite", ownImage: REF });
    expect(roomImageRequest(d, own)).toEqual({ room_image: "lite" });
    expect(roomImageView(d, own)).toMatchObject({ replacesRooms: true, leavesOwn: true });
    expect(roomImageView(draft({ roomImage: "own", ownImage: REF }), own).leavesOwn).toBe(false);
    expect(roomImageView(d, lite).leavesOwn).toBe(false);
  });
});

describe("ownImageProblem", () => {
  it("takes what the brain takes", () => {
    for (const ref of [
      "ghcr.io/acme/room:1",
      "localhost:5000/room",
      "acme/room",
      `ghcr.io/acme/room@sha256:${"a".repeat(64)}`,
      `ghcr.io/acme/room:1@sha256:${"0".repeat(64)}`,
      "",
    ]) {
      expect(ownImageProblem(ref), ref).toBeNull();
    }
  });

  it("refuses what the brain refuses, saying how to write it", () => {
    for (const ref of ["Acme/Room", "ghcr.io/acme/room:", "room@sha256:abc", "a b", "-room"]) {
      expect(ownImageProblem(ref), ref).toMatch(/not an image reference/);
    }
    // The brain's 255 bytes, counted as characters, which past the form they are: 255 is kept, 256 is not.
    expect(ownImageProblem(`r/${"a".repeat(253)}`)).toBeNull();
    expect(ownImageProblem(`r/${"a".repeat(254)}`)).toMatch(/at most 255 characters/);
    // A letter outside ASCII is never a reference, whatever its length.
    expect(ownImageProblem("é".repeat(130))).toMatch(/not an image reference/);
  });
});

describe("ownImageLength", () => {
  it("counts a typed reference in characters, as the counter shows it, once trimmed", () => {
    expect(ownImageLength("  ghcr.io/acme/room:1 ")).toBe(19);
    // Two bytes each in UTF-8, one character each to the person typing.
    expect(ownImageLength("é".repeat(201))).toBe(201);
    // One character, though two UTF-16 units and four bytes.
    expect(ownImageLength("😀")).toBe(1);
    expect(ownImageLength("   ")).toBe(0);
  });
});
