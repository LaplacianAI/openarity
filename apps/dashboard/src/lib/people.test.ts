import { describe, expect, it } from "vitest";

import type { KnownLine } from "@/api/types";
import { chatName, dayOf, notSaid, peopleSearch, whoseWord } from "@/lib/people";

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
    expect(peopleSearch({ kind: "bot" }).kind).toBe("bot");
    expect(peopleSearch({ q: "  ", kind: "guest", channel: "abc" })).toEqual({
      q: undefined,
      kind: undefined,
      channel: undefined,
    });
  });
});

describe("how a line agents know of someone is told", () => {
  const by = (learned_by: string | null, said_by: string) =>
    ({ about: { learned_by, said_by } }) as KnownLine;

  it.each([
    [by("Scout", "Priya"), "Scout, from what Priya said"],
    [by("Scout", ""), "Learned by Scout"],
    [by(null, "Priya"), "Written by Priya"],
    [by(null, ""), "Written by hand"],
  ])("says whose word it is", (line, says) => expect(whoseWord(line)).toBe(says));

  it("names a chat, or the channel it is on, never an id", () => {
    expect(chatName({ chat: "#finance", channel: "Acme" })).toBe("#finance");
    expect(chatName({ chat: null, channel: "Acme" })).toBe("a chat in Acme");
  });

  it("says a day, and the year only of another one", () => {
    const now = new Date("2026-12-25T00:00:00");
    expect(dayOf("2026-12-12", now)).toMatch(/12/);
    expect(dayOf("2026-12-12", now)).not.toMatch(/2026/);
    expect(dayOf("2027-01-04", now)).toMatch(/2027/);
    // A date is that day wherever it is read.
    expect(dayOf("2026-12-01", now)).toMatch(/\b1\b/);
  });

  it("says what an app cannot do for want of a scope", () => {
    expect(notSaid(["groups:read", "users:read"])).toBe("see who is in a channel");
    expect(notSaid(["users:read"])).toBe("see what people are called");
  });
});
