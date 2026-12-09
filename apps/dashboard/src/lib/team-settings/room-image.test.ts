import { describe, expect, it } from "vitest";

import type { RoomImage, SandboxProvider, TeamSettings } from "@/api/types";
import {
  hasOwnTemplate,
  ROOM_IMAGE_ABOUT,
  ROOM_IMAGES,
  type RoomImageDraft,
  roomImageChoices,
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
    expect(view).toEqual({ own: true, image: "lite", replacesRooms: false });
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
  const own: Pick<TeamSettings, "sandbox"> = {
    sandbox: {
      provider: "sandboxd",
      url: null,
      key_set: true,
      room_image: "own",
      own_image: "ghcr.io/acme/rooms:1",
    },
  };

  it("has words for every image", () => {
    for (const image of ["lite", "standard", "own"] as const) {
      expect(ROOM_IMAGE_ABOUT[image]).toMatch(/\S/);
    }
  });

  it("is offered only to a team that has one", () => {
    expect(roomImageChoices(stored("sandboxd", "lite"))).toBe(ROOM_IMAGES);
    expect(roomImageChoices(stored("sandboxd", "standard"))).toBe(ROOM_IMAGES);
    expect(roomImageChoices(own).map((c) => c.value)).toEqual(["lite", "standard", "own"]);
  });

  it("is kept by a save that leaves it chosen, which sends no image", () => {
    expect(roomImageRequest(draft({ roomImage: "own" }), asSettings(own))).toEqual({});
  });

  it("is left by choosing one of ours, which the brain takes as clearing it", () => {
    expect(roomImageRequest(draft({ roomImage: "lite" }), asSettings(own))).toEqual({
      room_image: "lite",
    });
    expect(roomImageView(draft({ roomImage: "lite" }), asSettings(own)).replacesRooms).toBe(true);
  });
});
