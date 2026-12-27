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
      // Its maker is gone: it is taken over first, then its new maker chooses.
      [{ paused_reason: "maker_gone" }, false, "Paused: its maker left the team."],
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
    // Its maker left while it was paused: nobody but who takes it over can.
    expect(scheduleFinding(none, false, true)).toBe(
      "Paused: it has no agent to run it. Its maker left the team: take it over to choose one.",
    );
    expect(watcherFinding({ ...waiting, agent_id: undefined })).toBe(
      "It has no agent to run it. Choose one.",
    );
  });
});
