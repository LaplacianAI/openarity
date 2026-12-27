import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, expect, it, vi } from "vitest";

import { listSessionChains } from "@/api";
import { useSessionChains } from "@/components/handovers/use-session-chains";

vi.mock("@/api", () => ({ listSessionChains: vi.fn() }));
const list = vi.mocked(listSessionChains);
const never = () => new Promise<never>(() => {});

beforeEach(() => {
  list.mockReset();
  list.mockResolvedValueOnce({ items: [] });
  list.mockRejectedValue(new Error("the store is away"));
});

/** A conversation read once, then not: its error said, nothing on its way. */
async function away() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const hook = renderHook(({ sid, signal }) => useSessionChains("t", sid, signal), {
    initialProps: { sid: "one", signal: "a" },
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
  await waitFor(() => expect(list).toHaveBeenCalledTimes(2));
  await waitFor(() => expect(hook.result.current.error).not.toBeNull());
  return hook;
}

it("does not call a read nobody asked for a retry", async () => {
  const { result, rerender } = await away();
  list.mockImplementation(never);
  rerender({ sid: "one", signal: "b" });
  await waitFor(() => expect(list).toHaveBeenCalledTimes(3));
  expect(result.current.retrying).toBe(false);
});

it("is retrying until its read ends, and not for the next one", async () => {
  const { result, rerender } = await away();
  let fail = () => {};
  list.mockImplementationOnce(
    () =>
      new Promise((_, no) => {
        fail = () => no(new Error("still away"));
      }),
  );
  act(() => result.current.retry());
  await waitFor(() => expect(result.current.retrying).toBe(true));
  fail();
  await waitFor(() => expect(result.current.retrying).toBe(false));
  expect(result.current.error?.message).toBe("still away");
  list.mockImplementation(never);
  rerender({ sid: "one", signal: "b" });
  await waitFor(() => expect(list).toHaveBeenCalledTimes(4));
  expect(result.current.retrying).toBe(false);
});

it("is still retrying when a newer read takes its place", async () => {
  const { result, rerender } = await away();
  list.mockImplementation(never);
  act(() => result.current.retry());
  await waitFor(() => expect(result.current.retrying).toBe(true));
  rerender({ sid: "one", signal: "b" });
  await waitFor(() => expect(list).toHaveBeenCalledTimes(4));
  await act(() => new Promise((r) => setTimeout(r, 20)));
  expect(result.current.retrying).toBe(true);
});

it("is retrying only in the conversation it was asked in", async () => {
  const { result, rerender } = await away();
  list.mockImplementation(never);
  act(() => result.current.retry());
  await waitFor(() => expect(result.current.retrying).toBe(true));
  rerender({ sid: "two", signal: "a" });
  expect(result.current.retrying).toBe(false);
  expect(result.current.error).toBeNull();
});
