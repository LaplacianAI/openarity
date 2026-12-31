import { describe, expect, it } from "vitest";

import type { Schedule, Watcher } from "@/api/types";

import {
  emptyScheduleDraft,
  emptyWatcherDraft,
  NEEDS_AGENT,
  scheduleDraftOf,
  scheduleRequest,
  scheduleUpdate,
  stillWrong,
  watcherDraftOf,
  watcherRequest,
  watcherUpdate,
} from "./schedule-draft";

const draft = (over: Partial<ReturnType<typeof emptyScheduleDraft>> = {}) => ({
  ...emptyScheduleDraft("Asia/Kolkata"),
  name: " standup ",
  objective: " Summarise yesterday. ",
  agent: { id: "a1", name: "triage" },
  ...over,
});

describe("a schedule's request", () => {
  it("sends what the form says, trimmed", () => {
    expect(scheduleRequest(draft())).toEqual({
      name: "standup",
      objective: "Summarise yesterday.",
      when: { kind: "cron", cron: "0 9 * * 1-5" },
      timezone: "Asia/Kolkata",
      agent_id: "a1",
    });
    expect(
      scheduleRequest(
        draft({
          mode: "repeat",
          every: "2",
          unit: "h",
          target: { kind: "own" },
        }),
      ),
    ).toMatchObject({
      when: { kind: "every", every_seconds: 7200 },
      target: { kind: "own" },
    });
    expect(
      scheduleRequest(draft({ mode: "once", date: "2026-12-01", time: "09:00" })),
    ).toMatchObject({
      when: { kind: "at", at: "2026-12-01T03:30:00.000Z" },
    });
  });

  it("says why it sends nothing", () => {
    const cases: [Partial<ReturnType<typeof emptyScheduleDraft>>, string][] = [
      [{ name: "  " }, "Name it."],
      [{ name: "x".repeat(81) }, "80 characters at most"],
      [{ objective: "" }, "Say what each run is to do."],
      [{ objective: "é".repeat(4001) }, "4001 characters; 4000 at most"],
      [{ cron: " " }, "Write a cron rule"],
      [{ mode: "repeat", every: "1.5" }, "whole number"],
      [{ mode: "repeat", every: "0", unit: "m" }, "at least a minute"],
      [{ mode: "repeat", every: "32", unit: "d" }, "at most 31 days"],
      [{ mode: "once", date: "" }, "Say the day and the time"],
      [
        { mode: "once", date: "2026-03-29", time: "01:30", zone: "Europe/London" },
        "the clocks skip it",
      ],
      [{ agent: null }, NEEDS_AGENT],
    ];
    for (const [over, want] of cases) {
      const got = scheduleRequest(draft(over));
      expect(
        typeof got === "string" && got.includes(want),
        `${JSON.stringify(over)}: ${JSON.stringify(got)}`,
      ).toBe(true);
    }
    expect(scheduleRequest(draft({ objective: "é".repeat(4000) }))).not.toBeTypeOf("string");
  });
});

const schedule: Schedule = {
  id: "s1",
  name: "standup",
  objective: "Summarise yesterday.",
  when: { kind: "every", every_seconds: 7200 },
  timezone: "Asia/Kolkata",
  agent_id: "a1",
  agent_name: "triage",
  target: { kind: "own" },
  session_id: "x",
  status: "active",
  upcoming: [],
  created_at: "",
  updated_at: "",
};

describe("a schedule's edit", () => {
  it("reads back into the form, and sends nothing when nothing changed", () => {
    const d = scheduleDraftOf(schedule);
    expect(d).toMatchObject({
      mode: "repeat",
      every: "2",
      unit: "h",
      agent: { id: "a1", name: "triage" },
    });
    expect(scheduleUpdate(schedule, d)).toEqual({});
  });

  it("sends only what changed", () => {
    const d = scheduleDraftOf(schedule);
    expect(scheduleUpdate(schedule, { ...d, name: "daily", every: "3" })).toEqual({
      name: "daily",
      when: { kind: "every", every_seconds: 10_800 },
    });
    expect(scheduleUpdate(schedule, { ...d, agent: { id: "a2", name: "ledger" } })).toEqual({
      agent_id: "a2",
    });
    expect(scheduleUpdate(schedule, { ...d, agent: null })).toBe(NEEDS_AGENT);
    expect(scheduleUpdate(schedule, { ...d, zone: "UTC" })).toEqual({ timezone: "UTC" });
  });

  // One left with no agent is edited to give it one, which starts it again
  // where that is what stopped it. Nothing else said of it is sent without.
  it("gives one its first agent, and resumes it only when the want of one paused it", () => {
    const none = { ...schedule, agent_id: undefined, agent_name: undefined };
    const paused = { ...none, status: "paused" as const, paused_reason: "no_agent" as const };
    const agent = { id: "a2", name: "ledger" };
    const d = scheduleDraftOf(paused);
    expect(d.agent).toBeNull();
    expect(scheduleUpdate(paused, { ...d, name: "daily" })).toBe(NEEDS_AGENT);
    expect(scheduleUpdate(paused, { ...d, name: "daily", agent })).toEqual({
      name: "daily",
      agent_id: "a2",
      status: "active",
    });
    expect(scheduleUpdate(none, { ...d, agent })).toEqual({ agent_id: "a2" });
    for (const paused_reason of ["by_person", "failing", "maker_gone"] as const)
      expect(scheduleUpdate({ ...paused, paused_reason }, { ...d, agent }), paused_reason).toEqual({
        agent_id: "a2",
      });
    // Refused the resume its maker may not make, it would not keep the agent.
    expect(scheduleUpdate({ ...paused, maker_cannot_resume: true }, { ...d, agent })).toEqual({
      agent_id: "a2",
    });
    const kept = { ...schedule, status: "paused" as const, paused_reason: "by_person" as const };
    expect(scheduleUpdate(kept, { ...scheduleDraftOf(kept), agent })).toEqual({ agent_id: "a2" });
  });

  it("stops saying an agent is missing once one is chosen, and nothing else", () => {
    const agent = { id: "a1", name: "triage" };
    expect(stillWrong(NEEDS_AGENT, null)).toBe(NEEDS_AGENT);
    expect(stillWrong(NEEDS_AGENT, agent)).toBeNull();
    expect(stillWrong("Name it.", agent)).toBe("Name it.");
  });

  it("reads a once back as its day and time, and sends a change of either", () => {
    const once = { ...schedule, when: { kind: "at" as const, at: "2026-12-01T03:30:00Z" } };
    const d = scheduleDraftOf(once);
    expect(d).toMatchObject({ mode: "once", date: "2026-12-01", time: "09:00" });
    expect(scheduleUpdate(once, d)).toEqual({});
    // The time alone changed: sent, not dropped.
    expect(scheduleUpdate(once, { ...d, time: "10:15" })).toEqual({
      when: { kind: "at", at: "2026-12-01T04:45:00.000Z" },
    });
    expect(scheduleUpdate(once, { ...d, date: "2026-12-02", time: "09:00" })).toEqual({
      when: { kind: "at", at: "2026-12-02T03:30:00.000Z" },
    });
  });

  it("keeps a once saved at the second of a repeated hour when nothing is changed", () => {
    const once = {
      ...schedule,
      timezone: "Europe/London",
      when: { kind: "at" as const, at: "2026-10-25T01:30:00Z" },
    };
    const d = scheduleDraftOf(once);
    expect(d).toMatchObject({ date: "2026-10-25", time: "01:30" });
    expect(scheduleUpdate(once, d)).toEqual({});
  });

  it("asks for a known zone before reading any rule in it", () => {
    const why = "Pick a time zone from the list, such as Europe/London.";
    expect(
      scheduleRequest(
        draft({ mode: "once", date: "2026-12-01", time: "09:00", zone: "Mars/Olympus" }),
      ),
    ).toBe(why);
    expect(scheduleRequest(draft({ mode: "cron", zone: "Mars/Olympus" }))).toBe(why);
    expect(scheduleRequest(draft({ mode: "repeat", zone: "Mars/Olympus" }))).toBe(why);
  });

  it("saves a rename of one whose zone this browser cannot read, the zone unchanged", () => {
    const far = { ...schedule, timezone: "Mars/Olympus" };
    const d = scheduleDraftOf(far);
    expect(scheduleUpdate(far, { ...d, name: "daily" })).toEqual({ name: "daily" });
    expect(scheduleUpdate(far, { ...d, every: "3" })).toEqual({
      when: { kind: "every", every_seconds: 10_800 },
    });
    // A once is read in its zone, so one this browser cannot read is still said.
    const once = { ...far, when: { kind: "at" as const, at: "2026-12-01T03:30:00Z" } };
    expect(
      scheduleUpdate(once, { ...scheduleDraftOf(once), date: "2026-12-01", time: "09:00" }),
    ).toBe("Pick a time zone from the list, such as Europe/London.");
    // A new zone is still checked.
    expect(scheduleUpdate(schedule, { ...scheduleDraftOf(schedule), zone: "Mars/Olympus" })).toBe(
      "Pick a time zone from the list, such as Europe/London.",
    );
  });

  it("asks for a day when a repeat is made a once", () => {
    const d = scheduleDraftOf(schedule);
    expect(scheduleUpdate(schedule, { ...d, mode: "once", date: "" })).toBe(
      "Say the day and the time it runs.",
    );
  });
});

const wdraft = (over: Partial<ReturnType<typeof emptyWatcherDraft>> = {}) => ({
  ...emptyWatcherDraft(),
  name: "prices",
  objective: "Tell me what moved.",
  url: "https://example.com/prices",
  agent: { id: "a1", name: "triage" },
  ...over,
});

describe("a watcher's request", () => {
  it("sends what each source takes", () => {
    expect(watcherRequest(wdraft({ selector: " #table ", every: "2", cooldown: "0" }))).toEqual({
      name: "prices",
      objective: "Tell me what moved.",
      source: "web_page",
      url: "https://example.com/prices",
      selector: "#table",
      every_seconds: 7200,
      cooldown_seconds: 0,
      agent_id: "a1",
    });
    expect(watcherRequest(wdraft({ source: "feed", selector: "#x" }))).not.toHaveProperty(
      "selector",
    );
    const hook = watcherRequest(wdraft({ source: "webhook", url: "", every: "2" }));
    expect(hook).toEqual({
      name: "prices",
      objective: "Tell me what moved.",
      source: "webhook",
      agent_id: "a1",
    });
  });

  it("says why it sends nothing", () => {
    expect(watcherRequest(wdraft({ url: "example.com" }))).toContain("starting https://");
    expect(watcherRequest(wdraft({ url: "ftp://x.example" }))).toContain("starting https://");
    expect(watcherRequest(wdraft({ cooldown: "8", cooldownUnit: "d" }))).toContain(
      "at most 7 days",
    );
    expect(watcherRequest(wdraft({ agent: null }))).toBe(NEEDS_AGENT);
    expect(watcherRequest(wdraft({ every: "30", everyUnit: "m" }))).not.toBeTypeOf("string");
  });
});

describe("a watcher's edit", () => {
  const w: Watcher = {
    id: "w1",
    name: "prices",
    objective: "Tell me what moved.",
    source: "web_page",
    url: "https://example.com/prices",
    selector: "#t",
    every_seconds: 7200,
    cooldown_seconds: 3600,
    agent_id: "a1",
    agent_name: "triage",
    target: { kind: "own" },
    session_id: "x",
    status: "active",
    created_at: "",
    updated_at: "",
  };
  it("sends only what changed, and clears a selector", () => {
    const d = watcherDraftOf(w);
    expect(watcherUpdate(w, d)).toEqual({});
    expect(watcherUpdate(w, { ...d, selector: "" })).toEqual({ selector: "" });
    expect(watcherUpdate(w, { ...d, cooldown: "0" })).toEqual({ cooldown_seconds: 0 });
    expect(watcherUpdate(w, { ...d, agent: { id: "a2", name: "x" } })).toEqual({ agent_id: "a2" });
    expect(watcherUpdate(w, { ...d, agent: null })).toBe(NEEDS_AGENT);
    const paused = {
      ...w,
      agent_id: undefined,
      status: "paused" as const,
      paused_reason: "no_agent" as const,
    };
    expect(watcherUpdate(paused, { ...d, agent: { id: "a2", name: "x" } })).toEqual({
      agent_id: "a2",
      status: "active",
    });
  });
});

it("reads seconds for what a device looks at, and holds a page to minutes", () => {
  const d = { ...emptyWatcherDraft(), name: "x", objective: "y", agent: { id: "a", name: "a" } };
  const page = { ...d, url: "https://example.com", every: "30", everyUnit: "s" as const };
  expect(watcherRequest(page)).toBe("How often it looks is at least a minute.");
  const w = {
    name: "x",
    objective: "y",
    source: "window",
    every_seconds: 10,
    cooldown_seconds: 300,
    agent_id: "a",
  } as Watcher;
  const there = watcherDraftOf(w);
  expect([there.every, there.everyUnit]).toEqual(["10", "s"]);
  expect(watcherUpdate(w, { ...there, every: "45" })).toEqual({ every_seconds: 45 });
  expect(watcherUpdate(w, { ...there, every: "9" })).toBe(
    "How often it looks is at least 10 seconds.",
  );
  expect(watcherUpdate(w, { ...there, cooldown: "0" })).toBe("The cooldown is at least a minute.");
});
