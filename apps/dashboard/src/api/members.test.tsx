import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { useTeamMembers } from "@/api/members";
import { setToken } from "@/api/token";
import { brain, TEAM } from "@/test/brain";

afterEach(() => {
  vi.unstubAllGlobals();
  setToken(null);
});

function wrapper({ children }: { children: ReactNode }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

describe("the team's members, as a screen knows them", () => {
  // Not asked for is not "still being read": that would be "…" for ever.
  it("are off, and not read, when not asked for", () => {
    const seen = brain({});
    const { result } = renderHook(() => useTeamMembers(TEAM, { when: false }), { wrapper });
    expect(result.current.members).toEqual({ known: "off" });
    expect(seen).toEqual([]);
  });

  // Another screen's read, still cached, is not asked for here.
  it("are off when not asked for, even with a read cached", () => {
    brain({});
    const client = new QueryClient();
    client.setQueryData(["members", TEAM], { items: [{ user_id: "u1", subject: "a" }] });
    const { result } = renderHook(() => useTeamMembers(TEAM, { when: false }), {
      wrapper: ({ children }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    });
    expect(result.current.members).toEqual({ known: "off" });
  });

  it("are read, or unread when the brain fails", async () => {
    brain({ "GET /teams/{id}/members": { body: { items: [{ user_id: "u1", subject: "a" }] } } });
    const read = renderHook(() => useTeamMembers(TEAM), { wrapper });
    expect(read.result.current.members).toEqual({ known: "reading" });
    await waitFor(() => expect(read.result.current.members.known).toBe("read"));

    brain({ "GET /teams/{id}/members": { status: 500, text: "down" } });
    const failed = renderHook(() => useTeamMembers(TEAM), { wrapper });
    await waitFor(() => expect(failed.result.current.members).toEqual({ known: "unread" }));
  });
});
