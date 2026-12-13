import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { STALLED_MS, useChoose } from "@/components/choose";
import { brain, team } from "@/test/brain";

const SID = "5e55a0b1-0000-4000-8000-000000000002";
const REF = "r1:7";
const SEND = "POST /teams/{id}/sessions/{sid}/messages";
const STORED = { status: 202, body: { session_id: SID, message_id: "m-tap" } };

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

function choosing() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  return renderHook(
    ({ settled }: { settled: Record<string, unknown> }) => useChoose("t1", SID, settled),
    { wrapper, initialProps: { settled: {} } },
  );
}

describe("a choice that settles", () => {
  it("keeps nothing for it once it settles, and never says it stalled", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    brain({ ...team(["run:write"]), [SEND]: STORED });
    const hook = choosing();
    act(() => hook.result.current.choose(REF, [1]));
    await waitFor(() => expect(vi.getTimerCount()).toBeGreaterThan(0));
    const before = vi.getTimerCount();

    hook.rerender({ settled: { [REF]: { values: ["fb"] } } });
    expect(hook.result.current.sending).toEqual({});
    expect(vi.getTimerCount()).toBe(before - 1);
    act(() => vi.advanceTimersByTime(STALLED_MS));
    expect(hook.result.current.errors).toEqual({});
  });

  it("starts no stall for a choice the stream settled before the send came back", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let answer: (r: typeof STORED) => void = () => {};
    brain({
      ...team(["run:write"]),
      [SEND]: () =>
        new Promise((r) => {
          answer = r;
        }),
    });
    const hook = choosing();
    act(() => hook.result.current.choose(REF, [1]));
    hook.rerender({ settled: { [REF]: { values: ["fb"] } } });
    const before = vi.getTimerCount();
    await act(async () => answer(STORED));
    await waitFor(() => expect(hook.result.current.sending).toEqual({}));
    expect(vi.getTimerCount()).toBe(before);
    act(() => vi.advanceTimersByTime(STALLED_MS));
    expect(hook.result.current.errors).toEqual({});
  });

  it("keeps no error for a send that fails after the stream settled it", async () => {
    let fail: (r: { status: number; text: string }) => void = () => {};
    brain({
      ...team(["run:write"]),
      [SEND]: () =>
        new Promise((r) => {
          fail = r;
        }),
    });
    const hook = choosing();
    act(() => hook.result.current.choose(REF, [1]));
    hook.rerender({ settled: { [REF]: { values: ["fb"] } } });
    await act(async () => fail({ status: 503, text: "the database is busy" }));
    await new Promise((r) => setTimeout(r, 20));
    expect(hook.result.current.errors).toEqual({});
    expect(hook.result.current.sending).toEqual({});
  });
});
