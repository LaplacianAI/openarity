import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { LoadMore } from "@/components/ui-bits";

function List({ hasMore, loading = false }: { hasMore: boolean; loading?: boolean }) {
  return (
    <>
      <LoadMore hasMore={hasMore} loading={loading} onClick={vi.fn()} loadedLabel="2 loaded" />
      <button type="button">Elsewhere</button>
    </>
  );
}

describe("Load more, once the list has ended", () => {
  it("leaves focus that was on it on the line saying so", async () => {
    const { rerender } = render(<List hasMore />);
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    rerender(<List hasMore={false} />);
    const end = screen.getByText("End of list");
    expect(end).toHaveFocus();
    expect(end).toHaveAttribute("data-focus-landing");
    // It takes focus only while it holds it: never a stop for Tab.
    await userEvent.click(screen.getByRole("button", { name: "Elsewhere" }));
    expect(end).not.toHaveAttribute("tabindex");
  });

  // Pressed, then the person went elsewhere: a later read that ends the list moves nothing.
  it("moves nothing once the person has pressed elsewhere", async () => {
    const { rerender } = render(<List hasMore />);
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    await userEvent.click(document.body);
    await act(async () => rerender(<List hasMore={false} />));
    expect(document.body).toHaveFocus();
  });

  it("moves nothing when it was never pressed", () => {
    const { rerender } = render(<List hasMore />);
    rerender(<List hasMore={false} />);
    expect(document.body).toHaveFocus();
  });
});

describe("Load more, while a page reads", () => {
  // Greyed while it reads, it may lose focus; it gets it back once the page is in.
  it("has focus back once a page is in and more remain", async () => {
    const { rerender } = render(<List hasMore />);
    const more = screen.getByRole("button", { name: "Load more" });
    await userEvent.click(more);
    rerender(<List hasMore loading />);
    more.blur();
    rerender(<List hasMore />);
    expect(more).toHaveFocus();
  });

  // A read that ended released it: a later end of the list, from a read in
  // the background, moves nothing.
  it("moves nothing when a later read ends the list", async () => {
    const { rerender } = render(<List hasMore />);
    await userEvent.click(screen.getByRole("button", { name: "Load more" }));
    rerender(<List hasMore loading />);
    rerender(<List hasMore />);
    screen.getByRole("button", { name: "Load more" }).blur();
    rerender(<List hasMore={false} />);
    expect(document.body).toHaveFocus();
  });

  // Safari doesn't focus a button it clicks: focus never was on it, so none is owed.
  it("moves nothing after a click that didn't focus it", async () => {
    const { rerender } = render(<List hasMore />);
    fireEvent.click(screen.getByRole("button", { name: "Load more" }));
    rerender(<List hasMore={false} />);
    expect(document.body).toHaveFocus();
  });
});
