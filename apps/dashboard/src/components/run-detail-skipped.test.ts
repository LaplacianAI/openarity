import { describe, expect, it } from "vitest";

import { skippedWords, wrapUpWords } from "./run-detail";

describe("a skipped step", () => {
  it("says what was skipped and that the run went on", () => {
    expect(skippedWords("critique")).toBe("Self-review skipped, the answer kept");
    expect(skippedWords("rewrite")).toBe("Rewrite skipped, the answer before it kept");
    expect(skippedWords("plan")).toBe("Plan skipped, answered without one");
  });

  it("names a step this build does not know without inventing one", () => {
    expect(skippedWords("search")).toBe("A step was skipped");
  });
});

describe("why a run was asked to finish", () => {
  it("names the reason, and no wrong one", () => {
    expect(wrapUpWords("budget")).toBe("token budget nearly spent");
    expect(wrapUpWords("time")).toBe("time nearly up");
    expect(wrapUpWords("steps")).toBe("steps nearly used up");
    expect(wrapUpWords("stuck")).toBe("it got no further");
    expect(wrapUpWords("asked")).toBe("its question waits for an answer");
    expect(wrapUpWords("something newer")).toBe("asked to finish");
  });
});
