import { describe, expect, it } from "vitest";

import type { TeamSettings } from "@/api/types";
import {
  effectiveImage,
  imageChanged,
  ownTemplate,
  roomImageRequest,
  STANDARD_MIN_MB,
  storedImage,
} from "@/lib/team-settings/room-image";

const stored = (room_image?: "lite" | "standard") =>
  ({ sandbox: { provider: "sandboxd", url: null, key_set: true, room_image } }) as TeamSettings;

const draft = {
  sandbox: "sandboxd",
  sandboxTemplate: "",
  roomImage: "lite" as const,
  sizeCustom: false,
  sizeMemory: "2",
};

describe("room image", () => {
  it("reads a brain that predates the choice as lite", () => {
    expect(storedImage(stored())).toBe("lite");
    expect(storedImage({ sandbox: undefined } as unknown as TeamSettings)).toBe("lite");
    expect(storedImage(stored("standard"))).toBe("standard");
  });

  it("is lite whatever is chosen while an E2B team names its own template", () => {
    const own = {
      ...draft,
      sandbox: "e2b",
      sandboxTemplate: " acme/ours ",
      roomImage: "standard" as const,
    };
    expect(ownTemplate(own)).toBe(true);
    expect(effectiveImage(own)).toBe("lite");
    // A template typed for another provider is not one.
    expect(ownTemplate({ ...own, sandbox: "daytona" })).toBe(false);
  });

  it("is a change only when the image a save leaves differs", () => {
    expect(imageChanged(draft, stored())).toBe(false);
    expect(imageChanged({ ...draft, roomImage: "standard" }, stored())).toBe(true);
    expect(imageChanged({ ...draft, roomImage: "standard" }, stored("standard"))).toBe(false);
  });

  it("holds Standard to its floor on a custom size only", () => {
    const standard = { ...draft, roomImage: "standard" as const, sizeCustom: true };
    expect(STANDARD_MIN_MB).toBe(768);
    expect(roomImageRequest({ ...standard, sizeMemory: "0.7" }, stored())).toMatch(/0.75 GB/);
    expect(roomImageRequest({ ...standard, sizeMemory: "0.75" }, stored())).toEqual({
      room_image: "standard",
    });
    expect(
      roomImageRequest({ ...standard, sizeCustom: false, sizeMemory: "0.5" }, stored()),
    ).toEqual({
      room_image: "standard",
    });
    // A lite team is never held to it.
    expect(roomImageRequest({ ...draft, sizeCustom: true, sizeMemory: "0.25" }, stored())).toEqual(
      {},
    );
  });
});
