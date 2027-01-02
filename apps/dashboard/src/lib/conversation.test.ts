import { describe, expect, it } from "vitest";

import type { Reply, Run } from "@/api/types";

import { awaitsReply, needsLook, readAgain, replyLine } from "./conversation";

const T = (min: number) => new Date(Date.UTC(2026, 10, 1, 9, min)).toISOString();

function run(id: string, min: number, extra: Partial<Run> = {}): Run {
  return {
    id,
    session_id: "s",
    agent: "triage",
    status: "succeeded",
    input: id,
    output: null,
    error: null,
    input_tokens: 0,
    output_tokens: 0,
    created_at: T(min),
    started_at: null,
    finished_at: null,
    parent_run_id: null,
    depth: 0,
    hub: false,
    ...extra,
  };
}

const reply = (extra: Partial<Reply>): Reply => ({
  kind: "answer",
  status: "pending",
  attempts: 0,
  last_error: null,
  sent_at: null,
  next_attempt_at: null,
  ...extra,
});

describe("replyLine", () => {
  it("says nothing for a run that answers no channel, or a brain that does not say", () => {
    expect(replyLine(null)).toBeNull();
    expect(replyLine(undefined)).toBeNull();
  });

  it("says a sent reply was sent, and when", () => {
    expect(replyLine(reply({ status: "sent", attempts: 1, sent_at: T(4) }))).toEqual({
      tone: "sent",
      text: "The answer was sent to the channel",
      when: { lead: " at ", iso: T(4) },
    });
  });

  // Not tried yet, or claimed and being posted: there is no failure to report.
  it("says a reply with no failure behind it is on its way", () => {
    expect(replyLine(reply({ attempts: 1 }))).toMatchObject({
      tone: "waiting",
      text: "Sending the answer to the channel…",
      when: null,
    });
  });

  it("says why a reply waiting to retry failed, and when it is tried again", () => {
    expect(
      replyLine(
        reply({ attempts: 2, last_error: "the reply URL answered 503", next_attempt_at: T(10) }),
      ),
    ).toEqual({
      tone: "waiting",
      text: "The answer has not reached the channel yet: the reply URL answered 503",
      when: { lead: ". Trying again at ", iso: T(10) },
    });
  });

  it("says a given-up reply was not sent, and why", () => {
    expect(
      replyLine(
        reply({
          status: "failed",
          attempts: 1,
          last_error: "custom: the channel has no reply URL",
        }),
      ),
    ).toMatchObject({
      tone: "failed",
      text: "The answer was not sent: custom: the channel has no reply URL",
    });
    expect(replyLine(reply({ status: "failed" }))?.text).toBe(
      "The answer was not sent: it was given up",
    );
  });

  it("names an apology as an apology", () => {
    expect(replyLine(reply({ kind: "apology", status: "sent", sent_at: T(4) }))?.text).toBe(
      "The apology was sent to the channel",
    );
  });

  it("keeps the page reading only while some reply is still on its way", () => {
    expect(awaitsReply([run("a", 1), run("b", 2, { reply: reply({ status: "sent" }) })])).toBe(
      false,
    );
    expect(awaitsReply([run("a", 1), run("b", 2, { reply: reply({}) })])).toBe(true);
  });
});

describe("the runs of a conversation, newest first", () => {
  const over = run("yes", 2);
  const waits = run("b", 1, { reply: reply({}) });
  it.each([
    {
      name: "an older one works",
      runs: [over, run("a", 1, { status: "running" })],
      again: "soon",
      look: true,
    },
    {
      name: "an older one waits",
      runs: [over, run("a", 1, { status: "waiting" })],
      again: "soon",
      look: false,
    },
    {
      name: "the newest is queued",
      runs: [run("a", 2, { status: "queued" })],
      again: "soon",
      look: false,
    },
    { name: "a reply is on its way", runs: [over, waits], again: "later", look: false },
    {
      name: "the newest failed",
      runs: [run("a", 2, { status: "failed" }), over],
      again: null,
      look: true,
    },
    {
      name: "an older one failed",
      runs: [over, run("a", 1, { status: "failed" })],
      again: null,
      look: false,
    },
    { name: "all are over", runs: [over], again: null, look: false },
    { name: "there are none", runs: [], again: null, look: false },
  ])("$name", ({ runs, again, look }) => {
    expect(readAgain(runs)).toBe(again);
    expect(needsLook(runs)).toBe(look);
  });
});
