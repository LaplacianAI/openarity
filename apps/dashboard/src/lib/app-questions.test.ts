import { describe, expect, it } from "vitest";

import { QuestionQueue } from "./app-questions";

describe("QuestionQueue", () => {
  it("shows one question at a time, in the order asked", async () => {
    const q = new QuestionQueue();
    const first = q.call("a", {});
    const second = q.say("hi");
    expect(q.snapshot().question).toMatchObject({ kind: "call", tool: "a" });
    q.answerCall("once");
    expect(await first).toBe("once");
    expect(q.snapshot().question).toMatchObject({ kind: "say", text: "hi" });
    q.answerSay(true);
    expect(await second).toBe(true);
    expect(q.snapshot().question).toBeNull();
  });

  it("keeps no more than three waiting", async () => {
    const q = new QuestionQueue();
    for (const t of ["a", "b", "c"]) void q.call(t, {});
    expect(await q.call("d", {})).toBe("busy");
    expect(await q.say("x")).toBe(false);
  });

  it("answers a refused tool no, queued or asked later, until it is asked again", async () => {
    const q = new QuestionQueue();
    const first = q.call("a", {});
    const queued = q.call("a", {});
    q.answerCall("no");
    expect(await first).toBe("no");
    expect(await queued).toBe("no");
    expect(await q.call("a", {})).toBe("no");
    expect(q.snapshot().refused).toEqual(["a"]);
    q.askAgain("a");
    expect(q.snapshot().refused).toEqual([]);
    void q.call("a", {});
    expect(q.snapshot().question).toMatchObject({ tool: "a" });
  });

  it("asks about one link at a time", async () => {
    const q = new QuestionQueue();
    const first = q.openLink("https://one.test/");
    expect(await q.openLink("https://two.test/")).toBe(false);
    expect(q.snapshot().link).toBe("https://one.test/");
    q.answerLink(true);
    expect(await first).toBe(true);
    expect(q.snapshot().link).toBeNull();
  });

  it("answers everything no, and forgets it, when its frame goes", async () => {
    const q = new QuestionQueue();
    const call = q.call("a", {});
    const say = q.say("hi");
    const link = q.openLink("https://x.test/");
    q.wasTooLarge("b");
    q.clear();
    expect([await call, await say, await link]).toEqual(["no", false, false]);
    expect(q.snapshot()).toEqual({ question: null, link: null, refused: [], tooLarge: [] });
  });

  it("tells who listens only when what is drawn changes, and keeps the same snapshot until then", () => {
    const q = new QuestionQueue();
    let told = 0;
    q.subscribe(() => told++);
    const before = q.snapshot();
    q.askAgain("never refused");
    expect(q.snapshot()).toBe(before);
    expect(told).toBe(0);
    void q.call("a", {});
    expect(told).toBe(1);
  });

  it("tells nobody when a frame with nothing waiting goes", () => {
    const q = new QuestionQueue();
    let told = 0;
    q.subscribe(() => told++);
    const before = q.snapshot();
    q.clear();
    expect(told).toBe(0);
    expect(q.snapshot()).toBe(before);
  });

  it("tells a listener that has stopped listening nothing", () => {
    const q = new QuestionQueue();
    let told = 0;
    const stop = q.subscribe(() => told++);
    stop();
    void q.call("a", {});
    expect(told).toBe(0);
  });

  it("names a tool too large to show once, however often it asks", () => {
    const q = new QuestionQueue();
    let told = 0;
    q.subscribe(() => told++);
    q.wasTooLarge("b");
    q.wasTooLarge("b");
    expect(q.snapshot().tooLarge).toEqual(["b"]);
    expect(told).toBe(1);
  });

  it("passes on a yes for the rest of the conversation as it was given", async () => {
    const q = new QuestionQueue();
    const call = q.call("a", {});
    q.answerCall("conversation");
    expect(await call).toBe("conversation");
    expect(q.snapshot().refused).toEqual([]);
  });

  it("takes an answer of the wrong kind as no answer", async () => {
    const q = new QuestionQueue();
    void q.say("hi");
    q.answerCall("once");
    expect(q.snapshot().question).toMatchObject({ kind: "say" });
  });
});
