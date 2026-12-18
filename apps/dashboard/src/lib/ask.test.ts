import { describe, expect, it } from "vitest";

import { ApiError } from "@/api/client";
import {
  ASK_LIMIT_BYTES,
  askProblem,
  askRefusal,
  choiceRefusal,
  chooseTheAgent,
  isNotTeamsAgent,
  NO_BUILDER_MODEL,
  Unanswered,
  unansweredRefusal,
} from "./ask";

describe("askProblem", () => {
  it("has nothing to say about an ordinary question", () => {
    expect(askProblem("What failed last night?")).toBeNull();
  });

  // The brain counts bytes, not characters: 35,000 euro signs are 105,000 bytes.
  it("counts the limit in bytes of UTF-8, as the brain does", () => {
    expect(askProblem("€".repeat(35_000))).toMatch(/more than 100 KB/);
    expect(askProblem("a".repeat(ASK_LIMIT_BYTES))).toBeNull();
    expect(askProblem("a".repeat(ASK_LIMIT_BYTES + 1))).toMatch(/more than 100 KB/);
  });

  it("catches a NUL character, which the brain refuses", () => {
    expect(askProblem("before\u0000after")).toMatch(/can't be sent/);
  });
});

// The brain's words for an agent of another team, or one deleted since
// (api.NotTeamsAgent). Only its 400 is that refusal: the same words in
// another status, or in an error that is not the brain's, are not.
describe("isNotTeamsAgent", () => {
  it("is the brain's 400 for an agent the team does not have", () => {
    expect(isNotTeamsAgent(new ApiError(400, "agent_id is not an agent of this team"))).toBe(true);
  });

  it("is no other status, and no error but the brain's", () => {
    expect(isNotTeamsAgent(new ApiError(409, "agent_id is not an agent of this team"))).toBe(false);
    expect(isNotTeamsAgent(new Error("agent_id is not an agent of this team"))).toBe(false);
    expect(isNotTeamsAgent(new ApiError(400, "input must be at most 100 KiB"))).toBe(false);
  });

  it("is what askRefusal says a deleted agent with", () => {
    expect(askRefusal(new ApiError(400, "agent_id is not an agent of this team")).text).toBe(
      "That agent is no longer in this team. Choose another.",
    );
  });
});

// The brain's own words for why a message went unanswered: the constants in
// apps/brain/internal/gateway/answer.go (mayNotStart, noAgentAnswers,
// noBuilderModel), which TestTheUnansweredReasonsKeepTheWordsTheDashboardReads
// holds to the phrases matched here. Both sides are pinned, so a change on
// either fails a test.
describe("unansweredRefusal reads the brain's reasons", () => {
  it.each([
    [
      "the sender's member may not start runs",
      "You can't start runs in this team. An admin can grant it.",
    ],
    [
      "no agent answers this conversation: start one with an agent",
      "No agent answers this conversation. Start a new one and choose who answers it.",
    ],
  ])("%s", (reason, text) => {
    expect(unansweredRefusal(reason)).toEqual({ text, settings: false });
  });

  it("sends the builder's missing model to Team settings", () => {
    expect(unansweredRefusal("the team has no model set, so its builder cannot run")).toEqual({
      text: NO_BUILDER_MODEL,
      settings: true,
    });
  });
});

describe("chooseTheAgent", () => {
  it("says the one sentence for what is started and what is connected", () => {
    expect(chooseTheAgent("it")).toBe("Choose the agent that answers it.");
    expect(chooseTheAgent("the channel")).toBe("Choose the agent that answers the channel.");
  });
});

describe("askRefusal", () => {
  // A 409 on asking is a rule of the brain's, said in its words.
  it("passes on the rule a 409 names", () => {
    expect(askRefusal(new ApiError(409, "this conversation is a schedule's")).text).toBe(
      "The brain refused it: this conversation is a schedule's.",
    );
  });

  it("says a refusal of the permission without naming it", () => {
    const r = askRefusal(new ApiError(403, "forbidden"));
    expect(r.settings).toBe(false);
    expect(r.text).toBe("You can't start runs in this team. An admin can grant it.");
  });

  it("passes on the rule a 400 names", () => {
    expect(askRefusal(new ApiError(400, "input must be at most 100 KiB")).text).toBe(
      "The brain refused it: input must be at most 100 KiB.",
    );
  });

  it("says another refusal was one, without guessing why", () => {
    expect(askRefusal(new ApiError(404, "no agent in this team has that name")).text).toBe(
      "The brain refused it.",
    );
  });

  it("tells a brain that is down or unreachable apart from a refusal", () => {
    for (const err of [new ApiError(502, "bad gateway"), new TypeError("Failed to fetch")]) {
      expect(askRefusal(err).text).toBe(
        "Couldn't reach the brain, so nothing was asked. Try again.",
      );
    }
  });
});

describe("unansweredRefusal", () => {
  // The brain stored the message and started no run; each of its reasons is
  // said in the dashboard's words, and only a missing model points at settings.
  it("says each reason the brain gives in the dashboard's words", () => {
    // gateway/answer.go: only the builder runs on the team's model.
    expect(unansweredRefusal("the team has no model set, so its builder cannot run")).toEqual({
      text: NO_BUILDER_MODEL,
      settings: true,
    });
    expect(
      unansweredRefusal("no agent answers this conversation: start one with an agent"),
    ).toEqual({
      text: "No agent answers this conversation. Start a new one and choose who answers it.",
      settings: false,
    });
    expect(unansweredRefusal("the sender's member may not start runs")).toEqual({
      text: "You can't start runs in this team. An admin can grant it.",
      settings: false,
    });
    expect(unansweredRefusal("the message has no text")).toEqual({
      text: "No run will answer it: the message has no text.",
      settings: false,
    });
  });

  it("is what asking says when the brain stored the question and started nothing", () => {
    expect(
      askRefusal(new Unanswered("the team has no model set, so its builder cannot run")),
    ).toEqual({
      text: NO_BUILDER_MODEL,
      settings: true,
    });
  });
});

describe("a refused choice", () => {
  // The brain's words, as apps/brain/internal/gateway/choice.go has them
  // (notShown, notOffered), whose own test holds the same words. Change
  // both together.
  const NOT_SHOWN = "a choice on nothing shown in this conversation";
  const NOT_OFFERED = "a choice of options the surface does not offer";

  it("says the question is no longer shown, in the brain's words for it", () => {
    expect(choiceRefusal({ reason: NOT_SHOWN })).toBe(
      "Your choice was not sent: this conversation no longer shows that question.",
    );
  });

  it("says the question does not offer it, in the brain's words for it", () => {
    expect(choiceRefusal({ reason: NOT_OFFERED })).toBe(
      "Your choice was not sent: the question does not offer that.",
    );
  });

  it("says why no run answers, for any other reason", () => {
    expect(choiceRefusal({ reason: "the team has no model set, so its builder cannot run" })).toBe(
      `Your choice was not sent. ${NO_BUILDER_MODEL}`,
    );
  });

  it("names the brain's refusal of a request it could not read", () => {
    expect(choiceRefusal({ error: new ApiError(400, "options must be numbers") })).toBe(
      "Your choice was not sent. The brain refused it: options must be numbers.",
    );
  });
});
