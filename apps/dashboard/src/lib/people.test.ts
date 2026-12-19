import { describe, expect, it } from "vitest";

import { peopleSearch } from "@/lib/people";

describe("peopleSearch", () => {
  it("keeps the filters it knows and drops the rest", () => {
    const id = "3f9a41c2-7e58-4b0d-9a11-8d2c0e5b71c1";
    expect(peopleSearch({ q: "pri", kind: "channel", channel: id })).toEqual({
      q: "pri",
      kind: "channel",
      channel: id,
    });
    // A linked search past the brain's 200 bytes is cut, never inside a character.
    expect(peopleSearch({ q: "界".repeat(67) }).q).toBe("界".repeat(66));
    // Spaces up to the limit, then text cut away: nothing is left to search for.
    expect(peopleSearch({ q: `${" ".repeat(200)}pri` }).q).toBeUndefined();
    expect(peopleSearch({ q: "  ", kind: "guest", channel: "abc" })).toEqual({
      q: undefined,
      kind: undefined,
      channel: undefined,
    });
  });
});
