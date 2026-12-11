import { describe, expect, it } from "vitest";

import type { ImprovementChange, ImprovementMemory, ImprovementWatch } from "@/api/types";
import {
  anyPassRunning,
  askedLead,
  conversationWords,
  costWords,
  dayWords,
  fieldWords,
  isScript,
  kindWords,
  listNames,
  memoryFacts,
  memoryUse,
  missingWrites,
  ownerWords,
  passOutcome,
  patternWords,
  prunedWords,
  scopeWords,
  signatureWords,
  tabOf,
  tabsFor,
  usualWords,
  waitingFinding,
  watchHeadline,
  writesNeeded,
} from "./improvements";

const NOW = Date.parse("2026-11-20T00:00:00Z");
const ago = (days: number) => new Date(NOW - days * 86_400_000).toISOString();

describe("waitingFinding", () => {
  it("says when nothing waits", () => {
    expect(waitingFinding([], false, NOW)).toBe("No changes wait for approval.");
  });

  it("names the count and how long the oldest has waited", () => {
    expect(waitingFinding([{ created_at: ago(1) }, { created_at: ago(3) }], false, NOW)).toBe(
      "2 changes wait for approval; the oldest for 3 days.",
    );
  });

  it("reads one change in the singular", () => {
    expect(waitingFinding([{ created_at: ago(3) }], false, NOW)).toBe(
      "1 change waits for approval, for 3 days.",
    );
  });

  it("does not claim an oldest past the first page", () => {
    expect(waitingFinding([{ created_at: ago(1) }, { created_at: ago(2) }], true, NOW)).toBe(
      "2 changes or more wait for approval.",
    );
  });
});

const agent = { id: "a1", name: "support-bot" };

describe("what deciding needs", () => {
  it("is the write the change would need by hand", () => {
    expect(writesNeeded({ kind: "skill_edit", agent })).toEqual(["skill:write"]);
    expect(writesNeeded({ kind: "skill_new", agent })).toEqual(["agent:write", "skill:write"]);
    expect(writesNeeded({ kind: "instructions", agent })).toEqual(["agent:write"]);
    expect(writesNeeded({ kind: "tools_narrow", agent })).toEqual(["agent:write"]);
  });

  it("is memory:write for a memory, with agent:write for an agent's", () => {
    expect(writesNeeded({ kind: "memory_new", agent: null })).toEqual(["memory:write"]);
    expect(writesNeeded({ kind: "memory_drop", agent })).toEqual(["memory:write", "agent:write"]);
  });

  it("names only what the caller lacks", () => {
    expect(missingWrites({ kind: "skill_new", agent }, (p) => p === "agent:write")).toEqual([
      "skill:write",
    ]);
    expect(missingWrites({ kind: "skill_new", agent }, () => true)).toEqual([]);
  });
});

describe("whose a proposal is", () => {
  it("is the agent, or whose memory it becomes", () => {
    expect(ownerWords({ agent, memory: null })).toBe("support-bot");
    expect(ownerWords({ agent: null, memory: { text: "x", scope: "team", always: false } })).toBe(
      "The team's memory",
    );
    expect(
      ownerWords({ agent: null, memory: { text: "x", scope: "conversation", always: true } }),
    ).toBe("A conversation's memory");
  });
});

describe("tabs", () => {
  it("shows a member Applied and Flagged, and an approver every tab", () => {
    expect(tabsFor(false)).toEqual(["applied", "flagged"]);
    expect(tabsFor(true)).toEqual(["waiting", "applied", "flagged", "closed", "passes"]);
  });

  it("falls back to the first tab the caller has", () => {
    expect(tabOf("waiting", false)).toBe("applied");
    expect(tabOf(undefined, true)).toBe("waiting");
    expect(tabOf("closed", true)).toBe("closed");
    expect(tabOf("passes", true)).toBe("passes");
    expect(tabOf("passes", false)).toBe("applied");
  });
});

describe("words", () => {
  it("speaks of a kind and a scope as a person does", () => {
    expect(kindWords("tools_narrow")).toBe("Tool limits");
    expect(kindWords("skill_new")).toBe("New skill");
    expect(kindWords("something_newer")).toBe("something newer");
    expect(scopeWords("invariant")).toBe("general");
    expect(scopeWords("domain")).toBe("domain");
    expect(scopeWords(null)).toBe("");
    expect(kindWords("memory_edit")).toBe("Memory edit");
  });

  it("knows a skill's script by its path", () => {
    expect(isScript("files/scripts/fetch.py")).toBe(true);
    expect(isScript("files/references/notes.md")).toBe(false);
    expect(isScript("body")).toBe(false);
  });

  it("finds what a list lost and gained, and treats no list as empty", () => {
    const change = (before: string[] | null, after: string[] | null): ImprovementChange => ({
      field: "skills",
      type: "list",
      before,
      after,
    });
    expect(listNames(change(["a", "b"], ["b", "c"]))).toEqual([
      { name: "a", change: "del" },
      { name: "b", change: "kept" },
      { name: "c", change: "add" },
    ]);
    expect(listNames(change(null, ["x"]))).toEqual([{ name: "x", change: "add" }]);
  });

  it("names a field in the agent page's words, and a skill's file by its path", () => {
    expect(fieldWords("mcp_servers")).toBe("MCP servers");
    expect(fieldWords("files/scripts/round.py")).toBe("scripts/round.py");
    expect(fieldWords("something_new")).toBe("something new");
  });
});

describe("passes", () => {
  it("reads a signature as words, with the target apart", () => {
    expect(signatureWords("instructions::skipped_step")).toEqual({
      part: "instructions",
      target: "",
      cause: "skipped step",
    });
    expect(signatureWords("tool:crm__close_ticket:misused_tool")).toEqual({
      part: "tool",
      target: "crm__close_ticket",
      cause: "misused tool",
    });
    expect(signatureWords("tool:crm:lookup:wrong_arg")).toEqual({
      part: "tool",
      target: "crm:lookup",
      cause: "wrong arg",
    });
  });

  it("knows when a pass is still running", () => {
    expect(anyPassRunning(undefined)).toBe(false);
    expect(
      anyPassRunning([{ items: [{ status: "done" }] }, { items: [{ status: "failed" }] }]),
    ).toBe(false);
    expect(
      anyPassRunning([{ items: [{ status: "done" }] }, { items: [{ status: "running" }] }]),
    ).toBe(true);
  });

  it("says what was pruned", () => {
    expect(prunedWords("skill:triage")).toBe("skill triage");
    expect(prunedWords("tool:crm/close")).toBe("tool crm/close");
    expect(prunedWords("odd")).toBe("odd");
  });

  it.each([
    [{ status: "running", proposed: 0, screened_out: 0, error: null }, "Running…"],
    [
      { status: "failed", proposed: 0, screened_out: 0, error: "model timed out" },
      "Failed: model timed out",
    ],
    [{ status: "failed", proposed: 0, screened_out: 0, error: null }, "Failed"],
    [{ status: "done", proposed: 0, screened_out: 0, error: null }, "Nothing to change"],
    [{ status: "done", proposed: 1, screened_out: 0, error: null }, "1 proposal"],
    [{ status: "done", proposed: 2, screened_out: 0, error: null }, "2 proposals"],
    [
      { status: "done", proposed: 1, screened_out: 1, error: null },
      "1 proposal, 1 held back by the screen",
    ],
    [
      { status: "done", proposed: 0, screened_out: 3, error: null },
      "Nothing to change, 3 held back by the screen",
    ],
    [
      { status: "done", proposed: 0, screened_out: 0, error: null, cut_short: true },
      "Cut short before it proposed anything",
    ],
    [
      { status: "done", proposed: 0, screened_out: 1, error: null, cut_short: true },
      "Cut short with none kept, 1 held back by the screen",
    ],
    [
      { status: "done", proposed: 2, screened_out: 1, error: null, cut_short: true },
      "2 proposals, then cut short, 1 held back by the screen",
    ],
  ] as const)("says what came of %o", (pass, said) => {
    expect(passOutcome({ cut_short: false, ...pass })).toBe(said);
  });
});

describe("the watch, in words", () => {
  const side = (runs: number, bad: number, extra: Partial<ImprovementWatch["before"]> = {}) => ({
    runs,
    bad,
    up: 0,
    down: 0,
    ...extra,
  });
  const watch = (extra: Partial<ImprovementWatch> = {}): ImprovementWatch => ({
    status: "flagged",
    flag: "worse",
    needed: 10,
    baseline_runs: 20,
    baseline_bad: 2,
    bar: 5,
    before: side(10, 2, { tokens: 1000, steps: 4, signature: 3 }),
    after: side(10, 7, { tokens: 1200, steps: 5, signature: 0 }),
    overlapping: [],
    started_at: "2026-11-01T00:00:00Z",
    ...extra,
  });

  it("says each state with its counts", () => {
    expect(watchHeadline(watch())).toBe(
      "Flagged, its runs went worse: 7 of 10 went wrong after, 2 of 10 before",
    );
    expect(watchHeadline(watch({ status: "watching", after: side(4, 1) }))).toBe(
      "Watching: 4 of 10 runs so far",
    );
    expect(watchHeadline(watch({ status: "cleared", flag: "costlier" }))).toBe(
      "Flagged (its runs cost more, with no fewer failures), then cleared: 7 of 10 went wrong after, 2 of 10 before",
    );
    expect(
      watchHeadline(watch({ status: "ended", ended_why: "reverted", after: side(3, 1) })),
    ).toBe("Ended when reverted: 3 of 10 runs counted");
    expect(
      watchHeadline(watch({ status: "ended", ended_why: "too_few_runs", after: side(2, 0) })),
    ).toBe("Ended with too few runs: 2 of 10 in 30 days");
  });

  it("says the usual rate and the bar, or that there is too little history", () => {
    expect(usualWords(watch())).toBe("Usually 2 of 20 went wrong; flagged at 5 of 10.");
    expect(usualWords(watch({ bar: null, baseline_runs: 4 }))).toBe(
      "Too little history to judge against: 4 runs before it.",
    );
  });

  it("says cost and the targeted pattern, and nothing for what was not counted", () => {
    expect(costWords(watch())).toBe("Tokens a run 1,000 → 1,200 · steps 4 → 5");
    expect(costWords(watch({ before: side(0, 0), after: side(0, 0) }))).toBeNull();
    expect(patternWords(watch())).toBe(
      "The pattern it targeted: in 3 of 10 runs before, 0 of 10 after",
    );
    expect(
      patternWords(watch({ before: side(10, 2, { signature: null }), after: side(10, 1) })),
    ).toBeNull();
  });
});

describe("a memory, in words", () => {
  const text = (before: string | null, after: string | null): ImprovementChange => ({
    field: "text",
    type: "text",
    before,
    after,
  });
  const value = (field: string, before: string, after: string): ImprovementChange => ({
    field,
    type: "value",
    before,
    after,
  });
  const team = (extra: Partial<ImprovementMemory> = {}): ImprovementMemory => ({
    text: "Prod runs on GKE.",
    scope: "team",
    always: false,
    valid_until: null,
    ...extra,
  });

  it("labels each fact a proposal shows, in reading order", () => {
    expect(
      memoryFacts({
        kind: "memory_new",
        changes: [text(null, "Prod runs on GKE.")],
        memory: team(),
      }),
    ).toEqual([{ label: "Remembers", text: "Prod runs on GKE.", muted: false }]);
    expect(
      memoryFacts({
        kind: "memory_edit",
        changes: [text("Prod runs on EKS.", "Prod runs on GKE.")],
        memory: team(),
      }),
    ).toEqual([
      { label: "Now", text: "Prod runs on EKS.", muted: true },
      { label: "Becomes", text: "Prod runs on GKE.", muted: false },
    ]);
    expect(
      memoryFacts({
        kind: "memory_drop",
        changes: [text("Prod runs on GKE.", null)],
        memory: team(),
      }),
    ).toEqual([{ label: "Forgets", text: "Prod runs on GKE.", muted: true }]);
  });

  it("shows the memory's wording when an edit changes only how it is used, and nothing without one", () => {
    expect(
      memoryFacts({ kind: "memory_edit", changes: [value("always", "off", "on")], memory: team() }),
    ).toEqual([{ label: "Keeps the wording", text: "Prod runs on GKE.", muted: false }]);
    expect(memoryFacts({ kind: "memory_new", changes: [], memory: null })).toEqual([]);
  });

  it("reads a last day as written, with no zone, and keeps what it cannot read", () => {
    expect(dayWords("2026-12-31")).toBe("31 Dec 2026");
    expect(dayWords("2026-09-05")).toBe("5 Sep 2026");
    expect(dayWords("2026-13-01")).toBe("2026-13-01");
    expect(dayWords("someday")).toBe("someday");
  });

  it("says how a new memory is used", () => {
    expect(
      memoryUse({ kind: "memory_new", changes: [], memory: team({ valid_until: "2026-12-31" }) }),
    ).toEqual([
      { label: "Used", value: "Found by search" },
      { label: "Holds until", value: "31 Dec 2026" },
    ]);
    expect(memoryUse({ kind: "memory_new", changes: [], memory: null })).toEqual([]);
  });

  it("says what an edit changes of its use, and only that", () => {
    expect(
      memoryUse({ kind: "memory_edit", changes: [value("always", "on", "off")], memory: team() }),
    ).toEqual([{ label: "Used", value: "Found by search", was: "In every prompt" }]);
    expect(
      memoryUse({
        kind: "memory_edit",
        changes: [value("valid_until", "2026-12-01", "2026-12-31")],
        memory: team({ always: true, valid_until: "2026-12-31" }),
      }),
    ).toEqual([
      { label: "Used", value: "In every prompt" },
      { label: "Holds until", value: "31 Dec 2026", was: "1 Dec 2026" },
    ]);
    expect(
      memoryUse({
        kind: "memory_edit",
        changes: [value("valid_until", "2026-12-01", "none")],
        memory: team({ always: true }),
      }),
    ).toEqual([
      { label: "Used", value: "In every prompt" },
      { label: "Holds until", value: "no last day", was: "1 Dec 2026" },
    ]);
  });

  it("leaves a last day an edit does not change without a was, and keeps one it cannot read", () => {
    expect(
      memoryUse({
        kind: "memory_edit",
        changes: [value("always", "on", "off")],
        memory: team({ valid_until: "2026-12-31" }),
      }),
    ).toEqual([
      { label: "Used", value: "Found by search", was: "In every prompt" },
      { label: "Holds until", value: "31 Dec 2026" },
    ]);
    expect(
      memoryUse({
        kind: "memory_edit",
        changes: [value("valid_until", "someday", "2026-12-31")],
        memory: team({ valid_until: "2026-12-31" }),
      }),
    ).toEqual([
      { label: "Used", value: "Found by search" },
      { label: "Holds until", value: "31 Dec 2026", was: "someday" },
    ]);
  });

  it("shows no fact for a kind that is not a memory's", () => {
    expect(
      memoryFacts({ kind: "instructions", changes: [text(null, "Be brief.")], memory: team() }),
    ).toEqual([]);
  });

  it("says where a memory came from with no speaker to name", () => {
    expect(askedLead(team({ scope: "conversation" }))).toBe("Belongs to");
    expect(askedLead(team())).toBe("Asked in");
    expect(askedLead(null)).toBe("Asked in");
  });

  it("says nothing of the use of a memory a drop takes away", () => {
    expect(memoryUse({ kind: "memory_drop", changes: [], memory: team({ always: true }) })).toEqual(
      [],
    );
  });

  it("names a conversation by its kind and its channel", () => {
    expect(conversationWords({ kind: "group", channel: "#release", readable: true })).toBe(
      "a group conversation on #release",
    );
    expect(conversationWords({ kind: "direct", readable: false })).toBe("a direct conversation");
    expect(conversationWords({ kind: "webhook", readable: true })).toBe("a conversation");
  });
});
