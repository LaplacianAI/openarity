import { describe, expect, it } from "vitest";

import { clampBytes, peopleSearch } from "@/lib/people";

describe("peopleSearch", () => {
  it("keeps the filters it knows and drops the rest", () => {
    const id = "3f9a41c2-7e58-4b0d-9a11-8d2c0e5b71c1";
    expect(peopleSearch({ q: "pri", kind: "channel", channel: id })).toEqual({
      q: "pri",
      kind: "channel",
      channel: id,
    });
    expect(peopleSearch({ q: "  ", kind: "guest", channel: "abc" })).toEqual({
      q: undefined,
      kind: undefined,
      channel: undefined,
    });
  });
});

describe("clampBytes", () => {
  it("leaves text within the limit as it is", () => {
    expect(clampBytes("a".repeat(200), 200)).toBe("a".repeat(200));
  });

  it("cuts at the limit in bytes, never inside a character", () => {
    // 67 three-byte characters are 201 bytes: 66 fit.
    expect(clampBytes("界".repeat(67), 200)).toBe("界".repeat(66));
    // A four-byte emoji that would cross the limit is left out whole.
    expect(clampBytes(`${"a".repeat(198)}🙂`, 200)).toBe("a".repeat(198));
  });
});
