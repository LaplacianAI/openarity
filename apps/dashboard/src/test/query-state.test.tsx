import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { RefreshFailed, Unsettled } from "@/components/query-state";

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
    // One placeholder row for each asked for.
    expect(screen.getByRole("status", { name: "Loading bots" }).children).toHaveLength(3);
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

describe("a read that fails again", () => {
  it("says nothing while the read is well", () => {
    const { container } = render(<RefreshFailed query={read({ data: [] })} what="the bots" />);
    expect(container).toBeEmptyDOMElement();
  });

  it("says what is shown may be out of date, with the reason and a retry", async () => {
    const query = read({ data: [], isError: true, error: new Error("the brain is down") });
    render(<RefreshFailed query={query} what="the bots" />);
    expect(screen.getByRole("status")).toHaveTextContent(
      "Couldn't refresh the bots: what is shown may be out of date. the brain is down",
    );
    await userEvent.click(screen.getByRole("button", { name: /try again/i }));
    expect(query.refetch).toHaveBeenCalledOnce();
  });

  it("says it couldn't be read when nothing was", () => {
    render(<RefreshFailed query={read({ isError: true })} what="who waits" />);
    expect(screen.getByRole("status")).toHaveTextContent("Couldn't read who waits.");
  });
});
