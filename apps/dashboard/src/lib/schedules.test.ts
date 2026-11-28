import { describe, expect, it } from "vitest";

import type { Watcher } from "@/api/types";

import { watcherFinding } from "./schedules";

const waiting: Watcher = {
  id: "w1",
  name: "deploys",
  objective: "Say what shipped.",
  source: "webhook",
  cooldown_seconds: 3600,
  hub: true,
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
