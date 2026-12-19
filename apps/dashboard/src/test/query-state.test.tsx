import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { Unsettled } from "@/components/query-state";

const read = (patch: Partial<Parameters<typeof Unsettled>[0]["query"]>) => ({
  isError: false,
  error: null,
  isRefetching: false,
  refetch: vi.fn(),
  ...patch,
});

describe("a read not yet in hand", () => {
  it("is a skeleton named for a screen reader while it loads", () => {
    render(<Unsettled query={read({})} what="the bots" loading="Loading bots" rows={3} />);
    expect(screen.getByRole("status", { name: "Loading bots" })).toBeInTheDocument();
  });

  it("says the brain's error, with a way to try again", async () => {
    const query = read({ isError: true, error: new Error("the brain is down") });
    render(<Unsettled query={query} what="the bots" loading="Loading bots" />);
    expect(screen.getByText(/the brain is down/)).toBeInTheDocument();
    expect(screen.queryByRole("status", { name: "Loading bots" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: /try again/i }));
    expect(query.refetch).toHaveBeenCalledOnce();
  });

  // A failure with no error to show is still a failure, never a skeleton forever.
  it("says a failure the brain gave no reason for", () => {
    render(<Unsettled query={read({ isError: true })} what="the bots" loading="Loading bots" />);
    expect(screen.getByText(/gave no reason/)).toBeInTheDocument();
    expect(screen.queryByRole("status", { name: "Loading bots" })).toBeNull();
  });
});
