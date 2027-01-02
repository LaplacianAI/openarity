import { describe, expect, it } from "vitest";

import type { SessionEnvelope, SessionEvent } from "@/api/types";

import {
  appsIn,
  atRest,
  type Conversation,
  compareTimes,
  empty,
  fold,
  handoverSignal,
  questionsIn,
  type RunTurn,
  readerOf,
  saying,
  shownIn,
  stepOf,
  toldIn,
  worked,
} from "./session-stream";

const at = "2026-11-13T10:00:00Z";
let n = 0;
/** Frames numbered in the order written, as the brain numbers them. */
function frames(...events: SessionEvent[]): SessionEnvelope[] {
  return events.map((e) => ({ ...e, seq: ++n }) as SessionEnvelope);
}
const all = (envs: SessionEnvelope[], from: Conversation = empty) => envs.reduce(fold, from);

const said = (id: string, text: string, pending = true): SessionEvent => ({
  kind: "message",
  data: {
    at,
    id,
    user_id: "u1",
    parts: [{ type: "text", text }],
    ...(pending ? { state: "pending" as const } : {}),
  },
});
const started = (run: string, agent = "hub", parent?: string, when = at): SessionEvent => ({
  kind: "run_started",
  data: { at: when, run_id: run, agent, ...(parent ? { parent_run_id: parent } : {}) },
});
const step = (run: string, s: number): SessionEvent => ({
  kind: "step_started",
  data: { at, run_id: run, step: s },
});
const text = (run: string, delta: string, s?: number): SessionEvent => ({
  kind: "text_message_chunk",
  data: { at, run_id: run, delta, ...(s ? { message_id: `${run}:${s}:text` } : {}) },
});
const thought = (run: string, delta: string, s?: number): SessionEvent => ({
  kind: "reasoning_message_chunk",
  data: { at, run_id: run, delta, ...(s ? { message_id: `${run}:${s}:reasoning` } : {}) },
});
const consumed = (run: string, ...ids: string[]): SessionEvent => ({
  kind: "message_consumed",
  data: { at, run_id: run, message_ids: ids },
});
const finished = (run: string, output: string, status = "succeeded" as const): SessionEvent => ({
  kind: "run_finished",
  data: { at: "2026-11-13T10:00:18Z", run_id: run, status, output },
});

describe("fold", () => {
  it("keeps the files sent with a message, in their order, apart from its text", () => {
    const pdf = { id: "f1", filename: "report.pdf", media_type: "application/pdf", size: 900 };
    const png = { id: "f2", filename: "chart.png", media_type: "image/png", size: 40 };
    const c = all(
      frames({
        kind: "message",
        data: {
          at,
          id: "m1",
          user_id: "u1",
          parts: [
            { type: "text", text: "summarise these" },
            { type: "file", file: pdf },
            { type: "file", file: png },
          ],
        },
      }),
    );
    expect(c.said.m1).toMatchObject({ text: "summarise these", files: [pdf, png] });
  });

  it("reads a message of files alone as one with no text", () => {
    const f = { id: "f1", filename: "a.txt", media_type: "text/plain", size: 3 };
    const c = all(
      frames({
        kind: "message",
        data: { at, id: "m1", user_id: "u1", parts: [{ type: "file", file: f }] },
      }),
    );
    expect(c.said.m1).toMatchObject({ text: "", files: [f] });
  });

  it("names no files for a message of text", () => {
    expect(all(frames(said("m1", "hi"))).said.m1?.files).toEqual([]);
  });

  it("reads a whole exchange: asked, taken, thought, called, answered", () => {
    const c = all(
      frames(
        said("m1", "why did it fail?"),
        started("r1"),
        consumed("r1", "m1"),
        step("r1", 1),
        thought("r1", "Need ", 1),
        thought("r1", "the logs.", 1),
        {
          kind: "tool_call_chunk",
          data: { at, run_id: "r1", tool_call_id: "c1", name: "read_logs", arguments: "{}" },
        },
        {
          kind: "tool_call_result",
          data: {
            at,
            run_id: "r1",
            tool_call_id: "c1",
            name: "read_logs",
            content: "timeout",
            duration_ms: 40,
          },
        },
        step("r1", 2),
        text("r1", "It timed ", 2),
        text("r1", "out.", 2),
        finished("r1", "It timed out."),
      ),
    );
    expect(c.order).toEqual([
      { kind: "said", id: "m1" },
      { kind: "run", id: "r1" },
    ]);
    expect(c.said.m1).toMatchObject({ text: "why did it fail?", pending: false, readBy: "r1" });
    const r = c.runs.r1;
    expect(r?.status).toBe("succeeded");
    expect(r?.output).toBe("It timed out.");
    expect(r?.steps.map((s) => [s.step, s.reasoning, s.text])).toEqual([
      [1, "Need the logs.", ""],
      [2, "", "It timed out."],
    ]);
    expect(r?.steps[0]?.tools).toEqual([
      { id: "c1", name: "read_logs", args: "{}", done: true, result: "timeout", ms: 40 },
    ]);
    // The message that started the run is not news inside it.
    expect(r?.steps.flatMap((s) => s.read)).toEqual([]);
  });

  it("shows nothing twice when a stream is followed again from an earlier frame", () => {
    const envs = frames(
      said("m1", "hi"),
      started("r1"),
      step("r1", 1),
      text("r1", "Hel", 1),
      text("r1", "lo", 1),
    );
    const once = all(envs);
    expect(all(envs, once)).toBe(once);
    expect(once.runs.r1?.steps[0]?.text).toBe("Hello");
  });

  it("puts a run handed work inside its parent, not in the conversation", () => {
    const c = all(
      frames(started("r1"), step("r1", 1), started("r2", "billing", "r1"), finished("r2", "paid")),
    );
    expect(c.order).toEqual([{ kind: "run", id: "r1" }]);
    expect(c.runs.r1?.children).toEqual(["r2"]);
    expect(worked(c, c.runs.r1 as never, Date.parse(at)).handed).toEqual(["billing"]);
  });

  it("lets a child whose parent it never saw stand on its own", () => {
    const c = all(frames(started("r2", "billing", "gone")));
    expect(c.order).toEqual([{ kind: "run", id: "r2" }]);
  });

  it("records a message read while the run worked at the step that read it", () => {
    const c = all(
      frames(
        started("r1"),
        step("r1", 1),
        said("m2", "also staging"),
        step("r1", 2),
        consumed("r1", "m2"),
      ),
    );
    expect(c.runs.r1?.steps.map((s) => s.read)).toEqual([[], ["m2"]]);
    expect(c.said.m2).toMatchObject({ pending: false, readBy: "r1" });
    expect(worked(c, c.runs.r1 as never, Date.parse(at)).read).toBe(1);
  });

  it("places writing with no message id on the step it follows", () => {
    // Recorded before writing kept its step.
    const c = all(
      frames(started("r1"), step("r1", 1), thought("r1", "hmm"), step("r1", 2), text("r1", "done")),
    );
    expect(c.runs.r1?.steps.map((s) => [s.reasoning, s.text])).toEqual([
      ["hmm", ""],
      ["", "done"],
    ]);
  });

  it("places writing by its message id even when its step was not seen", () => {
    const c = all(frames(started("r1"), text("r1", "late", 3)));
    expect(c.runs.r1?.steps.map((s) => [s.step, s.text])).toEqual([[3, "late"]]);
  });

  it("ignores events for a run it never saw start, and kinds it does not know", () => {
    const c = all(frames(text("ghost", "boo", 1), { kind: "other", name: "usage", data: {} }));
    expect(c.runs).toEqual({});
    expect(c.order).toEqual([]);
    expect(c.seen).toBe(n);
  });

  it("keeps a failure's error", () => {
    const c = all(
      frames(started("r1"), {
        kind: "run_finished",
        data: { at, run_id: "r1", status: "failed", error: "the model refused" },
      }),
    );
    expect(c.runs.r1).toMatchObject({ status: "failed", error: "the model refused", output: "" });
  });

  it("does not take a run twice", () => {
    const c = all(frames(started("r1"), step("r1", 1), started("r1", "other")));
    expect(c.runs.r1?.agent).toBe("hub");
    expect(c.order).toHaveLength(1);
  });

  it("does not repeat a step it already has", () => {
    const c = all(frames(started("r1"), step("r1", 1), step("r1", 1)));
    expect(c.runs.r1?.steps).toHaveLength(1);
  });

  it("does not mark a message read that it never saw", () => {
    const c = all(frames(consumed("r9", "m9")));
    expect(c.said).toEqual({});
  });

  it("keeps the files a run sent, in order, each call once", () => {
    const report = { id: "f1", filename: "report.pdf", media_type: "application/pdf", size: 9 };
    const chart = { id: "f2", filename: "chart.png", media_type: "image/png", size: 30 };
    const sent = (call: string, file: typeof report, caption?: string): SessionEvent => ({
      kind: "file_sent",
      data: { at, run_id: "r1", tool_call_id: call, file, ...(caption ? { caption } : {}) },
    });
    const c = all(
      frames(
        started("r1"),
        sent("c1", report, "Q3"),
        sent("c2", chart),
        sent("c1", report, "Q3"),
        finished("r1", "Here."),
      ),
    );
    expect(c.runs.r1?.files).toEqual([
      { toolCallId: "c1", file: report, caption: "Q3" },
      { toolCallId: "c2", file: chart, caption: "" },
    ]);
    expect(all(frames(sent("c9", report))).runs).toEqual({});
  });

  it("keeps what a run and its delegate asked, each once, with how each ended", () => {
    const asked = (
      run: string,
      id: string,
      agent: string,
      question: string,
      when: string,
    ): SessionEvent => ({
      kind: "asked",
      data: { at: when, run_id: run, tool_call_id: "c1", question_id: id, agent, question },
    });
    const c = all(
      frames(
        started("r1"),
        started("r2", "billing", "r1"),
        asked("r1", "q1", "hub", "Which tag?", "2026-11-13T10:00:01Z"),
        asked("r2", "q2", "billing", "Refund in full?", "2026-11-13T10:00:05Z"),
        asked("r1", "q1", "hub", "Which tag?", "2026-11-13T10:00:01Z"),
        {
          kind: "answered",
          data: { at: "2026-11-13T10:01:00Z", run_id: "r1", question_id: "q1", status: "answered" },
        },
        {
          kind: "answered",
          data: { at: "2026-11-13T10:02:00Z", run_id: "r2", question_id: "q2", status: "expired" },
        },
      ),
    );
    expect(c.runs.r1?.questions).toHaveLength(1);
    const root = c.runs.r1;
    if (!root) throw new Error("no root");
    expect(questionsIn(c, root).map((q) => `${q.agent}: ${q.question} (${q.status})`)).toEqual([
      "hub: Which tag? (answered)",
      "billing: Refund in full? (expired)",
    ]);
  });

  it("keeps what a run said at work, each call once, its delegates' too, oldest first", () => {
    const said = (
      run: string,
      call: string,
      agent: string,
      text: string,
      when: string,
    ): SessionEvent => ({
      kind: "said",
      data: { at: when, run_id: run, tool_call_id: call, agent, text },
    });
    const c = all(
      frames(
        started("r1"),
        started("r2", "release", "r1"),
        said("r1", "c1", "hub", "Starting the release.", "2026-11-13T10:00:01Z"),
        said("r2", "c1", "release", "v0.4.0 is tagged.", "2026-11-13T10:00:05Z"),
        said("r1", "c1", "hub", "Starting the release.", "2026-11-13T10:00:01Z"),
        said("r9", "c1", "nobody", "lost", "2026-11-13T10:00:02Z"),
      ),
    );
    expect(c.runs.r1?.told).toHaveLength(1);
    const root = c.runs.r1;
    if (!root) throw new Error("no root");
    expect(toldIn(c, root).map((t) => `${t.agent}: ${t.text}`)).toEqual([
      "hub: Starting the release.",
      "release: v0.4.0 is tagged.",
    ]);
    expect(c.runs.r9).toBeUndefined();
  });
});

describe("readerOf", () => {
  const ran = (envs: SessionEnvelope[]) => readerOf(all(envs));
  it("is nobody while nothing runs", () => {
    expect(ran(frames())).toBeUndefined();
    expect(ran(frames(started("r1"), finished("r1", "done")))).toBeUndefined();
  });
  it("is the root while it works alone", () => {
    expect(ran(frames(started("r1", "hub")))?.agent).toBe("hub");
  });
  it("is the deepest run at work, as the brain leaves a message for it", () => {
    const envs = frames(
      started("r1", "hub"),
      started("r2", "billing", "r1"),
      started("r3", "ledger", "r2"),
    );
    expect(ran(envs)?.agent).toBe("ledger");
  });
  it("goes back up as the deepest ends", () => {
    const envs = frames(
      started("r1", "hub"),
      started("r2", "billing", "r1"),
      finished("r2", "refunded"),
    );
    expect(ran(envs)?.agent).toBe("hub");
  });
  it("is the parent of delegates running side by side, as the brain leaves it", () => {
    const later = "2026-11-13T10:00:05Z";
    for (const envs of [
      frames(
        started("r1", "hub"),
        started("r2", "billing", "r1"),
        started("r3", "ledger", "r1", later),
      ),
      frames(
        started("r1", "hub"),
        started("r3", "ledger", "r1", later),
        started("r2", "billing", "r1"),
      ),
    ]) {
      expect(ran(envs)?.agent).toBe("hub");
    }
  });
  it("goes down to the one delegate left running once the others end", () => {
    const envs = frames(
      started("r1", "hub"),
      started("r2", "billing", "r1"),
      started("r3", "ledger", "r1"),
      finished("r2", "refunded"),
    );
    expect(ran(envs)?.agent).toBe("ledger");
  });
  it("stays with a running root whose one delegate waits, as only running children count", () => {
    const later = "2026-11-13T10:00:05Z";
    const waiting: SessionEvent = {
      kind: "run_waiting",
      data: { at: later, run_id: "r2", reason: "approval" },
    };
    const c = all(frames(started("r1", "hub"), started("r2", "billing", "r1"), waiting));
    expect(c.runs.r2?.status).toBe("waiting");
    expect(readerOf(c)?.agent).toBe("hub");
  });
  it("stops above side-by-side delegates deeper down", () => {
    const envs = frames(
      started("r1", "hub"),
      started("r2", "billing", "r1"),
      started("r3", "ledger", "r2"),
      started("r4", "stripe", "r2"),
    );
    expect(ran(envs)?.agent).toBe("billing");
  });
  it("is in the tree of the newest root at work, as the brain steers by root", () => {
    const later = "2026-11-13T10:00:05Z";
    const envs = frames(
      started("r1", "hub"),
      started("r2", "billing", "r1"),
      started("r3", "ledger", "r2"),
      started("r9", "support", undefined, later),
    );
    expect(ran(envs)?.agent).toBe("support");
  });
  it("is in the newest root's tree, its delegate if one works", () => {
    const later = "2026-11-13T10:00:05Z";
    const envs = frames(
      started("r1", "hub"),
      started("r9", "support", undefined, later),
      started("r10", "billing", "r9", later),
    );
    expect(ran(envs)?.agent).toBe("billing");
  });
  it("is a waiting root, newer than one running, as the brain steers the newest at work", () => {
    const later = "2026-11-13T10:00:05Z";
    const waiting: SessionEvent = {
      kind: "run_waiting",
      data: { at: later, run_id: "r9", reason: "approval" },
    };
    const c = all(
      frames(started("r1", "hub"), started("r9", "support", undefined, later), waiting),
    );
    expect(c.runs.r9?.status).toBe("waiting");
    expect(readerOf(c)?.agent).toBe("support");
  });
  it("is the running delegate of a waiting root", () => {
    const later = "2026-11-13T10:00:05Z";
    const waiting: SessionEvent = {
      kind: "run_waiting",
      data: { at: later, run_id: "r1", reason: "approval" },
    };
    const c = all(frames(started("r1", "hub"), started("r2", "billing", "r1", later), waiting));
    expect(c.runs.r1?.status).toBe("waiting");
    expect(readerOf(c)?.agent).toBe("billing");
  });
  it("passes over a newer root that has finished", () => {
    const later = "2026-11-13T10:00:05Z";
    const envs = frames(
      started("r1", "hub"),
      started("r9", "support", undefined, later),
      finished("r9", "done"),
    );
    expect(ran(envs)?.agent).toBe("hub");
  });
  it("is the greatest id of two roots started at once", () => {
    for (const order of [
      ["ra", "rb"],
      ["rb", "ra"],
    ]) {
      expect(ran(frames(...order.map((id) => started(id, id))))?.id).toBe("rb");
    }
  });
  it("ends on a parent cycle", () => {
    const envs = frames(started("r1", "hub", "r2"), started("r2", "billing", "r1"));
    expect(() => ran(envs)).not.toThrow();
    // Neither reaches a top-level run, so none is at work.
    expect(ran(envs)).toBeUndefined();
  });
  it("takes a run whose parent was never shown as top-level", () => {
    expect(ran(frames(started("r5", "ledger", "gone")))?.agent).toBe("ledger");
  });
  it("ignores a run that is its own parent", () => {
    // Its parent is shown, so it is not top-level, and no other run leads
    // down to it: the walk never starts from it, and cannot go round on it.
    const alone = frames(started("r1", "hub", "r1"));
    expect(() => ran(alone)).not.toThrow();
    expect(ran(alone)).toBeUndefined();
    const beside = frames(started("r1", "hub"), started("r2", "billing", "r2"));
    expect(ran(beside)?.agent).toBe("hub");
  });
});

/** The parent's delegated frame, as the brain sends it: a custom frame. */
const delegated = (child: string, background = true, name = "delegated"): SessionEvent => ({
  kind: "other",
  name: "custom",
  data: { name, value: { call_id: "c1", agent: "billing", run_id: child, depth: 1, background } },
});

describe("fold: delegates in the background", () => {
  it("marks a run its parent started in the background, before its own start arrives", () => {
    const c = all(frames(started("r1", "hub"), delegated("r2"), started("r2", "billing", "r1")));
    expect(c.backgroundRuns).toEqual({ r2: true });
    expect(c.runs.r1?.children).toEqual(["r2"]);
  });
  it.each<[string, SessionEvent]>([
    ["a delegate its parent holds", delegated("r2", false)],
    ["another custom frame", delegated("r2", true, "reported")],
    [
      "another kind named delegated",
      {
        kind: "other",
        name: "delegated",
        data: { run_id: "r2", background: true },
      } as SessionEvent,
    ],
    [
      "a delegated frame whose value is no object",
      { kind: "other", name: "custom", data: { name: "delegated", value: "r2" } } as SessionEvent,
    ],
    [
      "another kind shaped as a custom delegated frame",
      {
        kind: "other",
        name: "a_newer_kind",
        data: { name: "delegated", value: { run_id: "r2", background: true } },
      } as SessionEvent,
    ],
  ])("marks none for %s", (_, e) => {
    expect(all(frames(started("r1", "hub"), e)).backgroundRuns).toEqual({});
  });
  it("is the same conversation for a frame seen twice", () => {
    const envs = frames(started("r1", "hub"), delegated("r2"));
    const once = all(envs);
    expect(all(envs, once)).toBe(once);
  });
});

describe("fold: a wait's reason", () => {
  it.each([
    ["delegates", "delegates"],
    ["approval", "approval"],
    ["later", null],
  ] as const)("keeps %s as %s", (reason, want) => {
    const waits: SessionEvent = { kind: "run_waiting", data: { at, run_id: "r1", reason } };
    expect(all(frames(started("r1", "hub"), waits)).runs.r1?.waiting?.reason).toBe(want);
  });
});

describe("readerOf: delegates in the background", () => {
  const later = "2026-11-13T10:00:05Z";
  it("stays with the parent of its one delegate in the background, which never reads a message", () => {
    const envs = frames(started("r1", "hub"), delegated("r2"), started("r2", "billing", "r1"));
    expect(readerOf(all(envs))?.agent).toBe("hub");
  });
  it("is the root parked for its delegate in the background, which a message wakes", () => {
    const parked: SessionEvent = {
      kind: "run_waiting",
      data: { at: later, run_id: "r1", reason: "delegates" },
    };
    const c = all(
      frames(started("r1", "hub"), delegated("r2"), started("r2", "billing", "r1"), parked),
    );
    expect(c.runs.r1?.status).toBe("waiting");
    expect(readerOf(c)?.agent).toBe("hub");
  });
  it("counts a delegate in the background beside one held, as the brain does", () => {
    const envs = frames(
      started("r1", "hub"),
      delegated("r2"),
      started("r2", "billing", "r1"),
      started("r3", "ledger", "r1", later),
    );
    expect(readerOf(all(envs))?.agent).toBe("hub");
  });
  it("goes down to a held delegate once the one in the background has ended", () => {
    const envs = frames(
      started("r1", "hub"),
      delegated("r2"),
      started("r2", "billing", "r1"),
      started("r3", "ledger", "r1", later),
      finished("r2", "refunded"),
    );
    expect(readerOf(all(envs))?.agent).toBe("ledger");
  });
});

describe("atRest", () => {
  it("is at rest only when no top-level run works or waits", () => {
    expect(atRest(all(frames()))).toBe(true);
    expect(atRest(all(frames(started("r1"))))).toBe(false);
    expect(atRest(all(frames(started("r1"), finished("r1", "done"))))).toBe(true);
  });
  it("counts a run whose parent was never shown as top-level, as readerOf does", () => {
    expect(atRest(all(frames(started("r5", "ledger", "gone"))))).toBe(false);
  });
  it("passes over a run that is its own parent, as readerOf does", () => {
    expect(atRest(all(frames(started("r1", "hub", "r1"))))).toBe(true);
  });
});

describe("stepOf", () => {
  it("reads the step from a message id", () => {
    expect(stepOf("0192:2:text")).toBe(2);
    expect(stepOf(undefined)).toBeNull();
    expect(stepOf("nonsense")).toBeNull();
    expect(stepOf("r:0:text")).toBeNull();
  });
});

describe("saying", () => {
  it("is the latest text written, the one being written now", () => {
    const c = all(frames(started("r1"), step("r1", 1), text("r1", "first", 1), step("r1", 2)));
    expect(saying(c.runs.r1 as never)).toBe("first");
    expect(saying(all(frames(text("r1", "second", 2)), c).runs.r1 as never)).toBe("second");
  });
});

describe("worked", () => {
  it("counts steps and tools, and how long the run took", () => {
    const c = all(frames(started("r1"), step("r1", 1), step("r1", 2), finished("r1", "x")));
    expect(worked(c, c.runs.r1 as never, 0)).toMatchObject({ steps: 2, tools: 0, ms: 18000 });
  });

  it("has no time for a run whose clock it cannot read", () => {
    const c = all(
      frames({ kind: "run_started", data: { at: "nope", run_id: "r1", agent: "hub" } }),
    );
    expect(worked(c, c.runs.r1 as never, 0).ms).toBeNull();
  });
});

const asked = (run: string, id = "a1"): SessionEvent => ({
  kind: "approval_requested",
  data: {
    at,
    run_id: run,
    approval_id: id,
    tool_call_id: "c1",
    tool: "github__create_issue",
    class: "write",
    summary: "title: Bug",
    code: "K7QX",
    expires_at: "2026-11-13T11:00:00Z",
  },
});
const waits = (run: string, said = "I want to open an issue."): SessionEvent => ({
  kind: "run_waiting",
  data: { at, run_id: run, reason: "approval", said },
});
const decided = (
  id: string,
  decision: "approved" | "denied" | "expired" | "cancelled",
  extra: Record<string, unknown> = {},
): SessionEvent =>
  ({
    kind: "approval_decided",
    data: { at, run_id: "r1", approval_id: id, decision, ...extra },
  }) as SessionEvent;

describe("fold: approvals", () => {
  it("shows a request the run made, and the run waiting with its own words", () => {
    const c = all(frames(started("r1"), step("r1", 1), asked("r1"), waits("r1")));
    expect(c.requests.a1).toMatchObject({
      tool: "github__create_issue",
      class: "write",
      code: "K7QX",
      status: "pending",
      superseded: false,
    });
    expect(c.runs.r1).toMatchObject({
      status: "waiting",
      requests: ["a1"],
      waiting: { reason: "approval", said: "I want to open an issue." },
    });
  });

  it("settles a request when it is answered, saying who and where", () => {
    const c = all(
      frames(
        started("r1"),
        asked("r1"),
        waits("r1"),
        decided("a1", "approved", { by: "u2", via: "dashboard", scope: "run" }),
      ),
    );
    expect(c.requests.a1).toMatchObject({
      status: "approved",
      by: "u2",
      via: "dashboard",
      scope: "run",
    });
  });

  it("marks a request set aside because the person wrote again", () => {
    const c = all(
      frames(started("r1"), asked("r1"), decided("a1", "cancelled", { superseded: true })),
    );
    expect(c.requests.a1).toMatchObject({ status: "cancelled", superseded: true });
  });

  it("ignores an answer to a request it never saw", () => {
    const c = all(frames(started("r1"), decided("nope", "approved")));
    expect(c.requests).toEqual({});
  });

  it("does not show a request twice when a frame is read again", () => {
    const envs = frames(started("r1"), asked("r1"), waits("r1"));
    const once = all(envs);
    expect(all(envs, once)).toBe(once);
    expect(all(frames(asked("r1")), once).runs.r1?.requests).toEqual(["a1"]);
  });

  it("runs again once its next step starts, and the wait is over", () => {
    const c = all(frames(started("r1"), asked("r1"), waits("r1"), step("r1", 2)));
    expect(c.runs.r1).toMatchObject({ status: "running", waiting: null });
  });

  it("ends a waiting run that is cancelled", () => {
    const c = all(frames(started("r1"), waits("r1"), finished("r1", "", "cancelled" as never)));
    expect(c.runs.r1).toMatchObject({ status: "cancelled", waiting: null });
  });
});

describe("fold: surfaces", () => {
  const ui = (run: string, call: string, when = at, agent = "hub"): SessionEvent => ({
    kind: "ui",
    data: {
      at: when,
      run_id: run,
      tool_call_id: call,
      agent,
      spec: { createSurface: { components: [] } },
      surface: `${run}:7`,
    },
  });
  const tap = (id: string, ref: string, values: string[], user = "u1"): SessionEvent => ({
    kind: "message",
    data: {
      at,
      id,
      user_id: user,
      parts: [{ type: "text", text: "Pick? → Yes" }],
      choice: { surface: ref, values },
    },
  });

  it("puts what a run showed in its run, once a call", () => {
    const c = all(frames(started("r1"), ui("r1", "c1"), ui("r1", "c1")));
    expect(c.runs.r1?.shown).toEqual([
      expect.objectContaining({ runId: "r1", toolCallId: "c1", agent: "hub", surface: "r1:7" }),
    ]);
  });

  it("keeps the first choice on a surface, which the brain keeps", () => {
    const c = all(
      frames(
        started("r1"),
        ui("r1", "c1"),
        tap("m1", "r1:7", ["y"]),
        tap("m2", "r1:7", ["n"], "u2"),
      ),
    );
    expect(c.choices["r1:7"]).toEqual({ messageId: "m1", userId: "u1", values: ["y"], at });
    expect(c.said.m2?.choice).toEqual({ surface: "r1:7", values: ["n"] });
  });

  it("finds what a delegate showed under the run it works for, oldest first", () => {
    const c = all(
      frames(
        started("r1"),
        started("r2", "billing", "r1"),
        ui("r2", "c2", "2026-11-13T10:00:05Z", "billing"),
        ui("r1", "c1", "2026-11-13T10:00:01Z"),
      ),
    );
    expect(shownIn(c, c.runs.r1 as RunTurn).map((x) => x.toolCallId)).toEqual(["c1", "c2"]);
  });

  it("orders by time, not by the text of the time", () => {
    const c = all(
      frames(
        started("r1"),
        ui("r1", "late", "2026-11-13T10:00:05.5Z"),
        ui("r1", "early", "2026-11-13T10:00:05Z"),
      ),
    );
    expect(shownIn(c, c.runs.r1 as RunTurn).map((x) => x.toolCallId)).toEqual(["early", "late"]);
  });
});

describe("compareTimes", () => {
  it("orders by the microsecond, and holds a time equal however its fraction is written", () => {
    expect(compareTimes("2026-12-13T10:00:05.1234Z", "2026-12-13T10:00:05.12341Z")).toBeLessThan(0);
    expect(compareTimes("2026-12-13T10:00:05.12345Z", "2026-12-13T10:00:05.1234Z")).toBeGreaterThan(
      0,
    );
    expect(compareTimes("2026-12-13T10:00:05.1234Z", "2026-12-13T10:00:05.12340Z")).toBe(0);
    expect(compareTimes("2026-12-13T10:00:05Z", "2026-12-13T10:00:05.000Z")).toBe(0);
  });
});

describe("fold: apps", () => {
  const app = (run: string, seq: number, agent = "hub"): SessionEvent => ({
    kind: "app",
    data: {
      at,
      run_id: run,
      tool_call_id: `call-${seq}`,
      agent,
      app: `${run}:${seq}`,
      server: "floorplan",
      tool: "plan_desks",
      page: "a".repeat(64),
      csp: { connectDomains: ["https://api.floorplan.test"] },
      input: { floor: 3 },
      result: { content: [{ type: "text", text: "Nine desks are free." }] },
    },
  });
  const appCalled = (ref: string, status: "done" | "failed", run?: string): SessionEvent => ({
    kind: "app_called",
    data: {
      at,
      ...(run ? { run_id: run } : {}),
      app: ref,
      tool: "reserve_desks",
      by: "u1",
      status,
    },
  });

  it("keeps each app a run called once, a frame seen again included", () => {
    const envs = frames(started("r1"), app("r1", 3), app("r1", 4));
    const c = all([...envs, ...envs.slice(1).map((e) => ({ ...e, seq: e.seq + 100 }))]);
    expect(c.runs.r1?.apps.map((a) => a.ref)).toEqual(["r1:3", "r1:4"]);
    expect(c.runs.r1?.apps[0]).toMatchObject({
      server: "floorplan",
      tool: "plan_desks",
      input: { floor: 3 },
      csp: { connectDomains: ["https://api.floorplan.test"] },
    });
  });

  it("shows a delegate's app through the run it works for", () => {
    const c = all(frames(started("r1"), started("r2", "planner", "r1"), app("r2", 5, "planner")));
    expect(appsIn(c, c.runs.r1 as RunTurn).map((a) => [a.ref, a.agent])).toEqual([
      ["r2:5", "planner"],
    ]);
  });

  it("keeps what an app called by the app, after its run has ended and with no run at all", () => {
    const c = all(
      frames(
        started("r1"),
        app("r1", 3),
        finished("r1", "done"),
        appCalled("r1:3", "done", "r1"),
        appCalled("r1:3", "failed"),
      ),
    );
    expect(c.appCalls["r1:3"]?.map((x) => x.status)).toEqual(["done", "failed"]);
    // Followed again after a drop: the frames already seen change nothing.
    const again = all(
      frames(appCalled("r1:3", "done")).map((e) => ({ ...e, seq: 1 })),
      c,
    );
    expect(again.appCalls["r1:3"]).toHaveLength(2);
  });

  it("keeps a call that comes before its app, and the app after it", () => {
    const c = all(frames(started("r1"), appCalled("r1:3", "done", "r1"), app("r1", 3)));
    expect(c.appCalls["r1:3"]?.map((x) => x.status)).toEqual(["done"]);
    expect(c.runs.r1?.apps.map((a) => a.ref)).toEqual(["r1:3"]);
  });
});

describe("what a reply handed over", () => {
  const told = (run: string, call: string): SessionEvent => ({
    kind: "said",
    data: { at, run_id: run, tool_call_id: call, agent: "scout", text: "over to you" },
  });
  const handed = (run: string, call: string | undefined, id?: string): SessionEvent => ({
    kind: "other",
    name: "custom",
    data: {
      run_id: run,
      name: "handed",
      value: {
        tool_call_id: call,
        handed: [
          id ? { to: "l", state: "pending", handover_id: id } : { to: "l", state: "mentioned" },
        ],
      },
    },
  });

  it("is kept with its reply, the newest word of one written again", () => {
    const c = all(
      frames(
        started("r1"),
        told("r1", "c1"),
        told("r1", "c2"),
        handed("r1", "c1", "h1"),
        handed("r1", "c2", "h2"),
        handed("r1", "c1"),
      ),
    );
    const posts = c.runs.r1?.handed ?? [];
    expect(posts.map((p) => [p.toolCallId, p.names[0]?.handoverId])).toEqual([
      ["c2", "h2"],
      ["c1", null],
    ]);
  });

  it("is its last reply's when the event names none, and nobody's for a run not shown", () => {
    const c = all(
      frames(
        started("r1"),
        told("r1", "c1"),
        handed("r1", undefined, "h1"),
        handed("r9", "c1", "h2"),
      ),
    );
    expect(c.runs.r1?.handed.map((p) => p.toolCallId)).toEqual(["c1"]);
    expect(c.runs.r9).toBeUndefined();
  });

  it("keeps both of two an older brain sent for one reply", () => {
    const c = all(
      frames(
        started("r1"),
        told("r1", "c1"),
        handed("r1", undefined, "h1"),
        handed("r1", undefined, "h2"),
      ),
    );
    expect(c.runs.r1?.handed.map((p) => p.names.map((n) => n.handoverId))).toEqual([["h1", "h2"]]);
    const again = all(frames(handed("r1", undefined, "h1")), c);
    expect(again.runs.r1?.handed[0]?.names.map((n) => n.handoverId)).toEqual(["h2", "h1"]);
  });

  it("signals each hand-over and each top-level run's change, and nothing for mentions alone", () => {
    const talk = all(frames(started("r1"), told("r1", "c1"), handed("r1", "c1")));
    expect(handoverSignal(talk)).toBe("");
    const over = all(frames(handed("r1", "c1", "h1")), talk);
    const begun = all(frames(started("r2")), over);
    const ended = all(frames(finished("r2", "done")), begun);
    const child = all(frames(started("r3", "x", "r2")), ended);
    const signals = [over, begun, ended].map(handoverSignal);
    expect(new Set(["", ...signals]).size).toBe(4);
    expect(handoverSignal(child)).toBe(signals[2]);
  });
});

describe("fold: a yes that the brain took itself", () => {
  // A run that is over at once, with no steps: nothing is shown of one that never started.
  it.each([
    { start: true, output: "It is on." },
    { start: false, output: undefined },
  ])("shows its answer where it says that it started: $start", ({ start, output }) => {
    const c = all(
      frames(
        said("m1", "yes 4821", false),
        ...(start ? [started("r1")] : []),
        finished("r1", "It is on."),
      ),
    );
    expect(c.runs.r1?.output).toBe(output);
    expect(c.order).toHaveLength(start ? 2 : 1);
  });
});
