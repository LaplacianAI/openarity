import { describe, expect, it } from "vitest";

import { runStatusWord, waitingOn, waitReason, wokenByMessage } from "./waiting";

describe("waitReason", () => {
  it.each([
    ["approval", "approval"],
    ["question", "question"],
    ["sandbox", "sandbox"],
    ["delegates", "delegates"],
    ["later", null],
    ["toString", null],
    ["__proto__", null],
    ["", null],
    [undefined, null],
    [3, null],
  ] as const)("reads %s as %s", (raw, want) => {
    expect(waitReason(raw)).toBe(want);
  });
});

describe("waitingOn", () => {
  it.each([
    ["delegates", "its delegates in the background"],
    ["sandbox", "room in the sandbox"],
    ["approval", "your answer"],
    ["question", "your answer"],
    [null, "your answer"],
    [undefined, "your answer"],
  ] as const)("says %s as %s", (reason, want) => {
    expect(waitingOn(reason, "your answer")).toBe(want);
  });
});

describe("runStatusWord", () => {
  it.each([
    ["waiting", "delegates", "waiting for delegates"],
    ["waiting", "sandbox", "waiting for the sandbox"],
    ["waiting", "approval", "waiting"],
    ["waiting", "question", "waiting"],
    ["waiting", null, "waiting"],
    ["waiting", undefined, "waiting"],
    ["running", "delegates", "running"],
    ["succeeded", undefined, "succeeded"],
  ] as const)("says %s for %s as %s", (status, reason, want) => {
    expect(runStatusWord(status, reason)).toBe(want);
  });
});

describe("wokenByMessage", () => {
  it.each([
    ["delegates", true],
    ["sandbox", false],
    ["approval", false],
    ["question", false],
    [null, false],
    ["toString", false],
  ] as const)("says a run waiting on %s is woken: %s", (reason, want) => {
    expect(wokenByMessage(reason)).toBe(want);
  });
});
