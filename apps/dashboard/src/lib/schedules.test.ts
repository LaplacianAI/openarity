import { describe, expect, it } from "vitest";

import type { Schedule, Watcher } from "@/api/types";

import { scheduleFinding, watcherFinding } from "./schedules";

const waiting: Watcher = {
  id: "w1",
  name: "deploys",
  objective: "Say what shipped.",
  source: "webhook",
  cooldown_seconds: 3600,
  agent_id: "a1",
  agent_name: "triage",
  target: { kind: "own" },
  session_id: "x",
  status: "waiting_secret",
  created_at: "",
  updated_at: "",
};

describe("a watcher waiting for its secret", () => {
  it("tells only its maker to make one", () => {
    const cases: [boolean | null, string][] = [
      [true, "It starts once it has a secret: generate one, and give it to the sender."],
      [false, "It starts once its maker generates its secret."],
      // Who the reader is did not arrive: nobody is told to act.
      [null, "It starts once it has a secret."],
    ];
    for (const [mine, want] of cases)
      expect(watcherFinding(waiting, mine), String(mine)).toBe(want);
  });
});

describe("one with no agent to run it", () => {
  const none: Schedule = {
    id: "s1",
    name: "standup",
    objective: "o",
    when: { kind: "every", every_seconds: 3600 },
    timezone: "UTC",
    target: { kind: "own" },
    session_id: "x",
    status: "paused",
    paused_reason: "no_agent",
    upcoming: [],
    created_at: "",
    updated_at: "",
  };

  it("says so before anything else, and tells only its maker to choose", () => {
    const cases: [Partial<Schedule>, boolean | null, string][] = [
      [{}, true, "Paused: it has no agent to run it. Choose one to start it again."],
      [{}, false, "Paused: it has no agent to run it. Its maker can choose one."],
      [{}, null, "Paused: it has no agent to run it."],
      // Paused by hand, then its agent deleted: the agent is what is missing
      // now, and giving it one does not undo the pause.
      [
        { paused_reason: "by_person" },
        true,
        "Paused: it has no agent to run it. Choose one, then resume it.",
      ],
      [
        { status: "active", paused_reason: undefined },
        true,
        "It has no agent to run it. Choose one.",
      ],
      [
        { paused_reason: "maker_gone" },
        true,
        "Paused: it has no agent to run it. Choose one, then resume it.",
      ],
      [
        { status: "done", paused_reason: undefined },
        true,
        "It fired once, as it was set to, and will not fire again.",
      ],
    ];
    for (const [over, mine, want] of cases)
      expect(scheduleFinding({ ...none, ...over }, mine), JSON.stringify([over, mine])).toBe(want);
    // Not once they have it back, whatever it was paused for.
    expect(scheduleFinding({ ...none, paused_reason: "maker_cannot_run" }, true)).toBe(
      "Paused: it has no agent to run it. Choose one, then resume it.",
    );
    expect(watcherFinding({ ...waiting, agent_id: undefined })).toBe(
      "It has no agent to run it. Choose one.",
    );
  });
});

describe("one paused whose maker cannot start it again", () => {
  const base = {
    ...waiting,
    status: "paused",
    paused_reason: "by_person",
    created_by: "u-raj",
    maker_cannot_resume: true,
  } as const;
  const LOST = "Its maker left, or may no longer run it or post where it answers.";
  const HELP = "An admin can take it over";
  const ALONE =
    "It answers them alone, so only they can resume it, once they may again. Or delete it and make another.";
  const can = { can_take_over: true };
  const none = { agent_id: undefined, agent_name: undefined };

  it.each<[string, Partial<Watcher>, boolean | null, string]>([
    ["an admin can help", can, false, `Paused by a person. ${LOST} ${HELP}.`],
    ["and the reader is not known", can, null, `Paused by a person. ${LOST} ${HELP}.`],
    [
      "and it has no agent either",
      { ...can, ...none },
      false,
      `Paused: it has no agent to run it. ${LOST} ${HELP} and choose its agent.`,
    ],
    [
      "what paused it said so already",
      { ...can, paused_reason: "maker_gone" },
      false,
      `Paused: its maker left the team. ${HELP}.`,
    ],
    [
      "said so already, and it has no agent",
      { ...can, ...none, paused_reason: "maker_cannot_run" },
      false,
      `Paused: its maker may no longer run it, or post where it answers. ${HELP} and choose its agent.`,
    ],
    ["it answers them alone", {}, false, `Paused by a person. ${LOST} ${ALONE}`],
    [
      "it answers them alone, and has no agent",
      none,
      false,
      `Paused: it has no agent to run it. ${LOST} ${ALONE.replace("can resume", "can choose its agent and resume")}`,
    ],
    [
      "it kept failing",
      { ...can, paused_reason: "failing" },
      false,
      `Paused after 5 failed runs in a row, or a day of failing to read. ${LOST} ${HELP}.`,
    ],
    [
      "it answered one who is gone",
      { ...none, paused_reason: "maker_gone", created_by: undefined },
      false,
      "Paused: its maker left the team. It answered them alone: delete it and make another.",
    ],
    [
      "they read it",
      can,
      true,
      "Paused: you may no longer run it, or post where it answers. Once you may again, resume it, or an admin can take it over.",
    ],
    [
      "they read it, and it has no agent",
      none,
      true,
      "Paused: you may no longer run it, or post where it answers. Once you may again, choose its agent and resume it, or delete it.",
    ],
  ])("says what is left to do: %s", (_, over, mine, want) => {
    expect(watcherFinding({ ...base, ...over }, mine)).toBe(want);
  });

  it("says it of a schedule too, before what an agent asked of it", () => {
    const { source: _s, cooldown_seconds: _c, ...rest } = base;
    const s: Schedule = {
      ...rest,
      ...can,
      when: { kind: "every", every_seconds: 3600 },
      timezone: "UTC",
      upcoming: [],
      waiting_change: { says: "to pause it", since: "" },
    };
    expect(scheduleFinding(s, false)).toBe(`Paused by a person. ${LOST} ${HELP}.`);
  });
});
