/**
 * The team every screen is scoped to: chosen, or the first; and for a super
 * admin, whose list comes a page at a time, a chosen team past the first page
 * read on its own.
 */
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { brain, TEAM } from "@/test/brain";
import { isTeamId, useCurrentTeam } from "./session";
import { setToken } from "./token";

const OTHER = "7a2c9f5e-0000-4000-8000-0000000000aa";
const firstPage = {
  "GET /teams": { body: { items: [{ id: TEAM, name: "platform" }], next_cursor: "next" } },
};

function current() {
  setToken("a-token");
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  return { client, ...renderHook(() => useCurrentTeam(), { wrapper }) };
}

afterEach(() => {
  // Unmounted first: clearing the kept team tells a mounted hook, outside act.
  cleanup();
  window.sessionStorage.clear();
  setToken(null);
  vi.unstubAllGlobals();
});

describe("useCurrentTeam", () => {
  it("opens a chosen team past the first page once the brain answers for it", async () => {
    window.sessionStorage.setItem("openarity.team", OTHER);
    const seen = brain({
      ...firstPage,
      "GET /teams/{id}": { body: { id: OTHER, name: "facilities" } },
    });
    const { result } = current();
    await waitFor(() => expect(result.current.teamId).toBe(OTHER));
    expect(seen.map((s) => s.path)).toContain(`/teams/${OTHER}`);
  });

  it("names no team while it reads one, rather than the first", async () => {
    window.sessionStorage.setItem("openarity.team", OTHER);
    let answer: () => void = () => {};
    brain({
      ...firstPage,
      "GET /teams/{id}": () =>
        new Promise((r) => {
          answer = () => r({ body: { id: OTHER, name: "facilities" } });
        }),
    });
    const { result } = current();
    await waitFor(() => expect(result.current.isPending).toBe(true));
    await waitFor(() => expect(result.current.teams).toHaveLength(1));
    expect(result.current.teamId).toBeNull();
    answer();
    await waitFor(() => expect(result.current.teamId).toBe(OTHER));
  });

  it("does not open an answer for another team, and falls back to the first", async () => {
    window.sessionStorage.setItem("openarity.team", OTHER);
    brain({ ...firstPage, "GET /teams/{id}": { body: { id: TEAM, name: "platform" } } });
    const { result } = current();
    await waitFor(() => expect(result.current.teamId).toBe(TEAM));
  });

  it("does not open a deleted team, and falls back to the first", async () => {
    window.sessionStorage.setItem("openarity.team", OTHER);
    brain({
      ...firstPage,
      "GET /teams/{id}": {
        body: { id: OTHER, name: "facilities", deleted_at: "2026-12-01T00:00:00Z" },
      },
    });
    const { result } = current();
    await waitFor(() => expect(result.current.teamId).toBe(TEAM));
  });

  it("keeps the teams it read when reading them again fails", async () => {
    let reads = 0;
    brain({
      "GET /teams": () => {
        reads++;
        return reads === 1
          ? { body: { items: [{ id: TEAM, name: "platform" }] } }
          : { status: 500, body: { error: "down" } };
      },
    });
    const { result, client, rerender } = current();
    await waitFor(() => expect(result.current.teamId).toBe(TEAM));
    await act(() => client.refetchQueries({ queryKey: ["teams"] }));
    await waitFor(() => expect(client.getQueryState(["teams"])?.status).toBe("error"));
    rerender();
    expect(reads).toBe(2);
    expect(result.current.isError).toBe(false);
    expect(result.current.teamId).toBe(TEAM);
  });

  it("reads nothing for a kept team that is not an id", async () => {
    window.sessionStorage.setItem("openarity.team", "../whoami");
    const seen = brain(firstPage);
    const { result } = current();
    await waitFor(() => expect(result.current.teamId).toBe(TEAM));
    expect(seen.map((s) => s.path)).toEqual(["/teams"]);
  });
});

describe("isTeamId", () => {
  it("takes a team's id as the brain writes it, and nothing else", () => {
    expect(isTeamId(TEAM)).toBe(true);
    for (const no of ["", "../whoami", `${TEAM}/x`, TEAM.toUpperCase(), "x".repeat(36)]) {
      expect(isTeamId(no)).toBe(false);
    }
  });
});
