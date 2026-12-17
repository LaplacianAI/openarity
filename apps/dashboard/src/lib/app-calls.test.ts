import { afterEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/api/client";

import { CONSENT_REQUIRED, callFor } from "./app-calls";
import { LONGEST_WAIT_S, MOST_ASKED } from "./app-limits";

const callSessionApp = vi.hoisted(() => vi.fn());
vi.mock("@/api", () => ({ callSessionApp }));

afterEach(() => {
  callSessionApp.mockReset();
  vi.useRealTimers();
});

const caller = { teamId: "t", sessionId: "s", ref: "r:1", may: true, why: "" };
const ok = { content: [{ type: "text", text: "Reserved." }] };
const consent = () => new ApiError(409, CONSENT_REQUIRED);
const no = { ask: async () => "no" as const, signal: new AbortController().signal };

describe("callFor", () => {
  it("asks on the brain's 409, then calls again with the yes", async () => {
    callSessionApp.mockRejectedValueOnce(consent()).mockResolvedValueOnce(ok);
    const ask = vi.fn(async () => "conversation" as const);
    const result = await callFor(
      () => caller,
      "reserve",
      { a: 1 },
      {
        ask,
        signal: new AbortController().signal,
      },
    );
    expect(result).toEqual(ok);
    expect(ask).toHaveBeenCalledWith("reserve", { a: 1 });
    expect(callSessionApp.mock.calls.map((c) => c[3])).toEqual([
      { name: "reserve", arguments: { a: 1 } },
      { name: "reserve", arguments: { a: 1 }, consent: "conversation" },
    ]);
  });

  it("does not call for a reader who stopped being able to act while asked", async () => {
    callSessionApp.mockRejectedValueOnce(consent());
    let may = true;
    const result = await callFor(
      () => ({ ...caller, may, why: "Not yours now." }),
      "reserve",
      {},
      {
        ask: async () => {
          may = false;
          return "once";
        },
        signal: new AbortController().signal,
      },
    );
    expect(result).toEqual({ content: [{ type: "text", text: "Not yours now." }], isError: true });
    expect(callSessionApp).toHaveBeenCalledTimes(1);
  });

  it("refuses a call too large to show without asking", async () => {
    callSessionApp.mockRejectedValueOnce(consent());
    const ask = vi.fn();
    const result = await callFor(
      () => caller,
      "reserve",
      { x: "y".repeat(MOST_ASKED) },
      {
        ask,
        signal: new AbortController().signal,
      },
    );
    expect(result.isError).toBe(true);
    expect(ask).not.toHaveBeenCalled();
  });

  it("hands back another 409 as the brain's refusal, unasked", async () => {
    callSessionApp.mockRejectedValueOnce(new ApiError(409, "not a dashboard conversation"));
    const ask = vi.fn();
    const result = await callFor(() => caller, "reserve", {}, { ...no, ask });
    expect(result).toEqual({
      content: [{ type: "text", text: "not a dashboard conversation" }],
      isError: true,
    });
    expect(ask).not.toHaveBeenCalled();
  });

  it("waits no longer than the most, and tells who shows it when the wait ends", async () => {
    vi.useFakeTimers();
    callSessionApp
      .mockRejectedValueOnce(new ApiError(429, "slow down", 600))
      .mockResolvedValueOnce(ok);
    const ended = vi.fn();
    const paced = vi.fn(() => ended);
    const done = callFor(() => caller, "reserve", {}, { ...no, paced });
    await vi.advanceTimersByTimeAsync(LONGEST_WAIT_S * 1000 - 1);
    expect(callSessionApp).toHaveBeenCalledTimes(1);
    expect(paced).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(await done).toEqual(ok);
    expect(ended).toHaveBeenCalledTimes(1);
  });

  it("stops a wait the person stops, and calls nothing more", async () => {
    callSessionApp.mockRejectedValueOnce(new ApiError(429, "slow down", 30));
    let stop = () => {};
    const done = callFor(
      () => caller,
      "reserve",
      {},
      {
        ...no,
        paced: (s) => {
          stop = s;
          return () => {};
        },
      },
    );
    await vi.waitFor(() => expect(callSessionApp).toHaveBeenCalledTimes(1));
    stop();
    expect(await done).toEqual({
      content: [{ type: "text", text: "You stopped waiting for this call." }],
      isError: true,
    });
    expect(callSessionApp).toHaveBeenCalledTimes(1);
  });

  it("makes no call for a frame that is gone", async () => {
    const gone = new AbortController();
    gone.abort();
    const result = await callFor(() => caller, "reserve", {}, { ...no, signal: gone.signal });
    expect(result).toEqual({
      content: [{ type: "text", text: "The app was closed." }],
      isError: true,
    });
    expect(callSessionApp).not.toHaveBeenCalled();
  });

  it("says the call did not reach openarity when the network failed", async () => {
    callSessionApp.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    const result = await callFor(() => caller, "reserve", {}, no);
    expect(result).toEqual({
      content: [{ type: "text", text: "The call did not reach openarity." }],
      isError: true,
    });
  });
});
