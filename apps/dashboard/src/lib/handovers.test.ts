import { describe, expect, it } from "vitest";

import type { Handover, SessionChain } from "@/api/types";
import {
  cameFrom,
  handedPost,
  handoversById,
  handsOver,
  madeIn,
  markOf,
  shortPath,
  stoppedAfter,
} from "@/lib/handovers";

const handover = (id: string, extra: Partial<Handover> = {}): Handover => ({
  id,
  from_run_id: "r1",
  from_agent: "scout",
  to_agent: "ledger",
  hop: 1,
  state: "started",
  reason: null,
  run_id: "r2",
  run_status: "running",
  ...extra,
});

const chain = (extra: Partial<SessionChain> = {}): SessionChain => ({
  id: "c1",
  max_handovers: 5,
  path: ["scout", "ledger"],
  spent: 10,
  budget: 100,
  at_work: true,
  stoppable: true,
  run_id: "r2",
  stopped_at: null,
  stopped_by: null,
  called_off: 0,
  handovers: [handover("h1")],
  ...extra,
});

describe("handedPost", () => {
  it("reads each name, handed over or only mentioned, and the reply it was in", () => {
    const post = handedPost({
      said_seq: 4,
      tool_call_id: "c9",
      handed: [
        { to: "ledger", state: "pending", hop: 1, limit: 5, handover_id: "h1" },
        { to: "courier", state: "mentioned", reason: "it has no bot here" },
      ],
    });
    expect(post).toEqual({
      toolCallId: "c9",
      names: [
        { to: "ledger", handoverId: "h1", reason: "", person: false, notified: false },
        {
          to: "courier",
          handoverId: null,
          reason: "it has no bot here",
          person: false,
          notified: false,
        },
      ],
    });
    expect(post && handsOver(post)).toBe(true);
  });

  it("tells a person who was notified from one who was only named", () => {
    const post = handedPost({
      handed: [
        { to: "Raj", state: "notified", person: true },
        { to: "Sam", state: "mentioned", person: true, reason: "two people here" },
      ],
    });
    expect(post?.names.map((n) => markOf(n, new Map()))).toEqual([
      { kind: "notified", to: "Raj", reason: "" },
      { kind: "untold", to: "Sam", reason: "two people here" },
    ]);
    expect(post && handsOver(post)).toBe(false);
  });

  it("is null for data that names nobody, and does not hand over with mentions alone", () => {
    for (const bad of [
      null,
      "x",
      {},
      { handed: "x" },
      { handed: [] },
      { handed: [{ to: "" }, 3] },
    ]) {
      expect(handedPost(bad)).toBeNull();
    }
    const only = handedPost({ handed: [{ to: "courier", state: "mentioned", reason: "off" }] });
    expect(only?.toolCallId).toBeNull();
    expect(only && handsOver(only)).toBe(false);
  });
});

describe("markOf", () => {
  const name = { to: "Ledger", handoverId: "h1", reason: "", person: false, notified: false };
  const mark = (extra: Partial<Handover>) =>
    markOf(name, handoversById([chain({ handovers: [handover("h1", extra)] })]));

  it("follows a hand-over to its end", () => {
    expect(mark({ state: "pending", run_id: null, run_status: null })).toEqual({
      kind: "starting",
      to: "Ledger",
    });
    expect(mark({ run_status: "succeeded" })).toEqual({
      kind: "started",
      to: "Ledger",
      runId: "r2",
      status: "succeeded",
    });
    for (const state of ["steered", "woken"] as const) {
      expect(mark({ state })).toEqual({
        kind: "joined",
        to: "Ledger",
        runId: "r2",
        status: "running",
      });
    }
    expect(mark({ state: "refused", reason: "no budget", run_id: null })).toEqual({
      kind: "refused",
      to: "Ledger",
      reason: "no budget",
    });
  });

  it("claims no state for one the chains do not hold, and says why for a mention", () => {
    expect(markOf(name, new Map())).toEqual({ kind: "handed", to: "Ledger" });
    expect(
      markOf(
        { to: "Courier", handoverId: null, reason: "off", person: false, notified: false },
        new Map(),
      ),
    ).toEqual({
      kind: "mentioned",
      to: "Courier",
      reason: "off",
    });
  });
});

describe("a conversation's chains", () => {
  it("say where a run came from only for the run a hand-over started", () => {
    const joined = handover("h2", { state: "steered", run_id: "r3" });
    const by = cameFrom([chain({ max_handovers: 8, handovers: [handover("h1"), joined] })]);
    expect([...by.keys()]).toEqual(["r2"]);
    expect(by.get("r2")?.of).toBe(8);
  });

  it("count what was made without what was refused", () => {
    const c = chain({
      handovers: [
        handover("h1"),
        handover("h2", { state: "pending" }),
        handover("h3", { state: "refused", reason: "the chain was stopped" }),
        handover("h4", { state: "refused", reason: "the chain's budget is spent" }),
      ],
    });
    expect(madeIn(c)).toBe(2);
  });

  it("tell a stop after the chain's last run, once the chain is over", () => {
    const at = "2026-12-22T04:42:00Z";
    expect(stoppedAfter([chain(), chain({ stopped_at: at })]).size).toBe(0);
    expect([...stoppedAfter([chain({ stopped_at: at, at_work: false })]).keys()]).toEqual(["r2"]);
    expect(stoppedAfter([chain({ at_work: false })]).size).toBe(0);
  });
});

it("shows a long path by its first and its newest agents", () => {
  expect(shortPath(["a", "b", "c", "d", "e"])).toEqual(["a", "b", "c", "d", "e"]);
  expect(shortPath(["a", "b", "c", "d", "e", "f"])).toEqual(["a", null, "d", "e", "f"]);
});
