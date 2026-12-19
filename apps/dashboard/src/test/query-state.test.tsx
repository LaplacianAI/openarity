import { onlineManager, QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { type ReactNode, useState } from "react";
import { describe, expect, it, onTestFinished, vi } from "vitest";

import { ApiError } from "@/api/client";
import { LoadMoreFailed, RefreshFailed, Settled, Unsettled } from "@/components/query-state";

const read = (patch: Partial<Parameters<typeof Unsettled>[0]["query"]>) => ({
  isError: false,
  error: null,
  isFetching: false,
  isRefetching: false,
  fetchStatus: "idle" as const,
  errorUpdatedAt: 0,
  refetch: vi.fn(),
  ...patch,
});

describe("a read not yet in hand", () => {
  it("is a skeleton named for a screen reader while it loads", () => {
    render(<Unsettled query={read({})} what="the bots" loading="Loading bots" rows={3} />);
    // One placeholder row for each asked for.
    const region = screen.getByRole("status", { name: "Loading bots" });
    expect(region.querySelectorAll("[data-slot=skeleton]")).toHaveLength(3);
  });

  // The error is a change in the region the skeleton was in, so it is read out.
  it("says a failure in the same live region it loaded in", () => {
    const loading = read({});
    const { rerender } = render(
      <Unsettled query={loading} what="the bots" loading="Loading bots" />,
    );
    const region = screen.getByRole("status", { name: "Loading bots" });
    rerender(
      <Unsettled
        query={read({ isError: true, error: new ApiError(500, "the brain is down") })}
        what="the bots"
        loading="Loading bots"
      />,
    );
    expect(screen.getAllByRole("status")).toEqual([region]);
    expect(region).toHaveTextContent(
      /Couldn't load the bots\..*The brain said: the brain is down\./,
    );
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("says the brain's error, with a way to try again", async () => {
    const query = read({ isError: true, error: new Error("the brain is down") });
    render(<Unsettled query={query} what="the bots" loading="Loading bots" />);
    // A polite status: other reads on the page may be failing with it.
    expect(screen.getByRole("status")).toHaveTextContent(/the brain is down/i);
    expect(screen.queryByRole("alert")).toBeNull();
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
  // Its region is there all along, empty, so a failure is a change in it, which is read out.
  it("says nothing while the read is well, in a region already there", () => {
    const { rerender } = render(<RefreshFailed query={read({ data: [] })} what="the bots" />);
    const region = screen.getByRole("status");
    expect(region).toBeEmptyDOMElement();
    rerender(
      <RefreshFailed
        query={read({ data: [], isError: true, error: new ApiError(500, "down") })}
        what="the bots"
      />,
    );
    expect(screen.getAllByRole("status")).toEqual([region]);
    expect(region).toHaveTextContent("Couldn't refresh the bots");
  });

  it("says what is shown may be out of date, with the reason and a retry", async () => {
    const query = read({ data: [], isError: true, error: new ApiError(500, "the brain is down") });
    render(<RefreshFailed query={query} what="the bots" />);
    expect(screen.getByRole("status")).toHaveTextContent(
      "Couldn't refresh the bots: what is shown may be out of date. The brain said: the brain is down.",
    );
    await userEvent.click(screen.getByRole("button", { name: /try again/i }));
    expect(query.refetch).toHaveBeenCalledOnce();
  });

  // The brain never answered: its words aren't put in its mouth.
  it("says a failure to reach the brain in the failure's own words", () => {
    const error = new TypeError("the request could not reach the brain");
    render(<RefreshFailed query={read({ data: [], isError: true, error })} what="the bots" />);
    expect(screen.getByRole("status")).toHaveTextContent(
      "Couldn't refresh the bots: what is shown may be out of date. The request could not reach the brain.",
    );
    expect(screen.getByRole("status")).not.toHaveTextContent("The brain said");
  });

  it("says it couldn't be read when nothing was", () => {
    render(<RefreshFailed query={read({ isError: true })} what="who waits" />);
    expect(screen.getByRole("status")).toHaveTextContent("Couldn't read who waits.");
  });
});

const paged = (patch: object) => ({
  ...read({ data: { pages: [] } }),
  isFetchNextPageError: false,
  ...patch,
});

describe("a next page that fails", () => {
  it("says so under what was read, with no retry of its own", () => {
    render(
      <LoadMoreFailed
        query={paged({
          isError: true,
          isFetchNextPageError: true,
          error: new ApiError(500, "page two is down"),
        })}
      />,
    );
    expect(screen.getByRole("status")).toHaveTextContent(
      "Couldn't load the next page; Load more tries again. The brain said: page two is down.",
    );
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("is not a refresh that failed", () => {
    const query = paged({ isError: true, isFetchNextPageError: true, error: new Error("x") });
    render(<RefreshFailed query={query} what="the chats" />);
    expect(screen.getByRole("status")).toBeEmptyDOMElement();
  });

  it("is said by Settled for a paged read, and only for one", () => {
    const failed = {
      isError: true,
      isFetchNextPageError: true,
      error: new Error("page two is down"),
    };
    const { unmount } = render(
      <Settled
        query={{ ...paged(failed), data: { pages: [] } }}
        what="the chats"
        loading="Loading chats"
      >
        {() => <p>rows</p>}
      </Settled>,
    );
    expect(screen.getAllByRole("status").map((x) => x.textContent)).toEqual([
      "",
      expect.stringContaining("Couldn't load the next page"),
    ]);
    unmount();
    // A read that isn't paged has no next page to fail: its failure is a refresh.
    render(
      <Settled
        query={{ ...read({ isError: true, error: new Error("down") }), data: [] }}
        what="the bots"
        loading="Loading bots"
      >
        {() => <p>rows</p>}
      </Settled>,
    );
    expect(screen.getByRole("status")).toHaveTextContent("Couldn't refresh the bots");
  });
});

describe("a retry that works", () => {
  // The read swaps the part the line sat in (an empty state, held in a
  // section of its own, for a table), so focus can't go there: it goes to
  // the named part of the page still standing around it.
  function Swapping({
    retry,
    later,
  }: {
    retry: () => Promise<{ isError: boolean }>;
    /** Gets the way to make a later read work, as a background refetch would. */
    later?: (works: () => void) => void;
  }) {
    const [state, setState] = useState<"failed" | "read">("failed");
    later?.(() => setState("read"));
    const query = {
      ...read({ data: [], isError: state === "failed", error: new Error("down") }),
      refetch: async () => {
        const result = await retry();
        if (!result.isError) setState("read");
        return result;
      },
    };
    return (
      <section aria-label="Bots">
        {/* Unnamed: nothing a screen reader could say on landing there. */}
        <section>
          {state === "failed" ? (
            <section aria-label="No bots">
              <div>
                <RefreshFailed query={query} what="the bots" />
              </div>
              <p>No bots yet</p>
            </section>
          ) : (
            <table aria-label="Bots of Acme" />
          )}
        </section>
      </section>
    );
  }

  it("moves focus to the part it refreshed, which loses its tabindex once left", async () => {
    render(
      <>
        <Swapping retry={async () => ({ isError: false })} />
        <button type="button">Elsewhere</button>
      </>,
    );
    await userEvent.click(screen.getByRole("button", { name: /try again/i }));
    const region = screen.getByRole("region", { name: "Bots" });
    // Once the page has drawn what was read, which comes after the click resolves.
    await waitFor(() => expect(region).toHaveFocus());
    expect(region).toContainElement(screen.getByRole("table", { name: "Bots of Acme" }));
    // A place to read from, not a control: it draws no ring.
    expect(region).toHaveAttribute("data-focus-landing");
    await userEvent.click(screen.getByRole("button", { name: "Elsewhere" }));
    expect(region).not.toHaveAttribute("tabindex");
    expect(region).not.toHaveAttribute("data-focus-landing");
  });

  it("doesn't scroll what it lands on to its top", async () => {
    const focus = vi.spyOn(HTMLElement.prototype, "focus");
    onTestFinished(() => focus.mockRestore());
    render(<Swapping retry={async () => ({ isError: false })} />);
    await userEvent.click(screen.getByRole("button", { name: /try again/i }));
    await waitFor(() => expect(screen.getByRole("region", { name: "Bots" })).toHaveFocus());
    expect(focus).toHaveBeenLastCalledWith({ preventScroll: true });
  });

  // A retry that threw asked for nothing either.
  it("moves nothing when a later read works after a retry that threw", async () => {
    let works = () => {};
    render(
      <Swapping
        retry={async () => {
          throw new Error("the network went away");
        }}
        later={(w) => {
          works = w;
        }}
      />,
    );
    const again = screen.getByRole("button", { name: /try again/i });
    await userEvent.click(again);
    again.blur();
    await act(async () => works());
    expect(screen.getByRole("table", { name: "Bots of Acme" })).toBeInTheDocument();
    expect(document.body).toHaveFocus();
  });

  // A press anywhere else while it reads is the person's: focus stays theirs.
  it("moves nothing after a press elsewhere while it read", async () => {
    let answer: (r: { isError: boolean }) => void = () => {};
    render(
      <Swapping
        retry={() =>
          new Promise((resolve) => {
            answer = resolve;
          })
        }
      />,
    );
    await userEvent.click(screen.getByRole("button", { name: /try again/i }));
    await userEvent.click(document.body);
    await act(async () => answer({ isError: false }));
    expect(screen.getByRole("table", { name: "Bots of Acme" })).toBeInTheDocument();
    expect(document.body).toHaveFocus();
  });

  // Safari doesn't focus a button it clicks: focus stays where it was, never fell.
  it("leaves focus that never left where it was", async () => {
    render(
      <>
        <input aria-label="Typing" />
        <Swapping retry={async () => ({ isError: false })} />
      </>,
    );
    const typing = screen.getByRole("textbox", { name: "Typing" });
    typing.focus();
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /try again/i }));
    });
    expect(screen.getByRole("table", { name: "Bots of Acme" })).toBeInTheDocument();
    expect(typing).toHaveFocus();
  });

  it("leaves focus on its button when it fails again", async () => {
    render(<Swapping retry={async () => ({ isError: true })} />);
    const again = screen.getByRole("button", { name: /try again/i });
    await userEvent.click(again);
    expect(again).toHaveFocus();
    expect(screen.getByRole("region", { name: "Bots" })).not.toHaveAttribute("tabindex");
  });

  // A retry that failed asked for nothing: a background read that works later moves no focus.
  it("moves nothing when a later read works after a retry that failed", async () => {
    let works = () => {};
    render(
      <Swapping
        retry={async () => ({ isError: true })}
        later={(w) => {
          works = w;
        }}
      />,
    );
    const again = screen.getByRole("button", { name: /try again/i });
    await userEvent.click(again);
    again.blur();
    await act(async () => works());
    expect(screen.getByRole("table", { name: "Bots of Acme" })).toBeInTheDocument();
    expect(document.body).toHaveFocus();
  });

  it("leaves focus where it was moved while it read", async () => {
    let answer: (r: { isError: boolean }) => void = () => {};
    render(
      <>
        <Swapping
          retry={() =>
            new Promise((resolve) => {
              answer = resolve;
            })
          }
        />
        <input aria-label="Typing" />
      </>,
    );
    await userEvent.click(screen.getByRole("button", { name: /try again/i }));
    screen.getByRole("textbox", { name: "Typing" }).focus();
    await act(async () => answer({ isError: false }));
    expect(screen.getByRole("textbox", { name: "Typing" })).toHaveFocus();
  });
});

describe("a retry, with a real read", () => {
  // A read with nothing in hand that is read again starts afresh: its error
  // is gone until the read ends. The failure and its button stay meanwhile.
  function client(children: ReactNode) {
    const c = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    return <QueryClientProvider client={c}>{children}</QueryClientProvider>;
  }
  function Bots({ answer }: { answer: () => Promise<{ items: number[] }> }) {
    const q = useQuery({ queryKey: ["bots"], queryFn: answer });
    return (
      <section aria-label="Bots">
        <Settled query={q} what="the bots" loading="Loading bots">
          {() => <p>rows</p>}
        </Settled>
      </section>
    );
  }
  function Members({ answer }: { answer: () => Promise<{ items: number[] }> }) {
    const q = useQuery({ queryKey: ["members"], queryFn: answer });
    return (
      <section aria-label="People">
        <RefreshFailed query={q} what="the team's members" />
        <p>rows</p>
      </section>
    );
  }

  it("keeps the failure and its button, with focus, while a first read is tried again", async () => {
    let release: (fail: boolean) => void = () => {};
    let first = true;
    const answer = () => {
      if (first) {
        first = false;
        return Promise.reject(new ApiError(500, "down"));
      }
      return new Promise<{ items: number[] }>((ok, no) => {
        release = (fail) => (fail ? no(new ApiError(500, "still down")) : ok({ items: [1] }));
      });
    };
    render(client(<Bots answer={answer} />));
    const again = await screen.findByRole("button", { name: /try again/i });
    await userEvent.click(again);
    // While it reads: the same button, busy, still holding focus; no skeleton.
    expect(screen.getByRole("button", { name: /try again/i })).toBe(again);
    expect(again).toBeDisabled();
    expect(screen.queryByRole("status", { name: "Loading bots" })).toBeNull();
    // A browser may take focus off a greyed button (jsdom keeps it): as if it did.
    const fell = vi.spyOn(document, "activeElement", "get").mockReturnValue(document.body);
    const refocus = vi.spyOn(again, "focus");
    await act(async () => release(true));
    fell.mockRestore();
    // Failed again: the button is back, given focus again, saying the new reason.
    await waitFor(() => expect(again).toBeEnabled());
    expect(refocus).toHaveBeenCalledWith({ preventScroll: true });
    expect(again).toHaveFocus();
    expect(screen.getByRole("status")).toHaveTextContent("The brain said: still down.");

    await userEvent.click(again);
    await act(async () => release(false));
    await waitFor(() => expect(screen.getByRole("region", { name: "Bots" })).toHaveFocus());
    expect(screen.getByText("rows")).toBeInTheDocument();
  });

  // A line with nothing read under it stays while it is tried again, so focus isn't moved early.
  it("keeps a line with nothing read while it is tried again", async () => {
    let release: () => void = () => {};
    let first = true;
    const answer = () => {
      if (first) {
        first = false;
        return Promise.reject(new ApiError(500, "down"));
      }
      return new Promise<{ items: number[] }>((_, no) => {
        release = () => no(new ApiError(500, "down"));
      });
    };
    render(client(<Members answer={answer} />));
    const again = await screen.findByRole("button", { name: /try again/i });
    await userEvent.click(again);
    expect(screen.getByRole("status")).toHaveTextContent("Couldn't read the team's members.");
    expect(again).toHaveFocus();
    expect(screen.getByRole("region", { name: "People" })).not.toHaveAttribute("tabindex");
    await act(async () => release());
    await waitFor(() => expect(again).toBeEnabled());
    expect(again).toHaveFocus();
  });

  // Offline, a retry waits to be back online rather than running: it is
  // still out, so the failure and its busy button stay, with focus.
  it("keeps the failure and its button while a retry waits to be back online", async () => {
    let first = true;
    const answer = () => {
      if (first) {
        first = false;
        return Promise.reject(new ApiError(500, "down"));
      }
      return Promise.resolve({ items: [1] });
    };
    render(client(<Bots answer={answer} />));
    const again = await screen.findByRole("button", { name: /try again/i });
    onlineManager.setOnline(false);
    onTestFinished(() => onlineManager.setOnline(true));
    await userEvent.click(again);
    await act(async () => {});
    expect(screen.getByRole("button", { name: /try again/i })).toBe(again);
    expect(again).toBeDisabled();
    expect(again).toHaveFocus();
    expect(screen.queryByRole("status", { name: "Loading bots" })).toBeNull();
    // Back online, the retry runs, and focus lands on what it read.
    await act(async () => onlineManager.setOnline(true));
    await waitFor(() => expect(screen.getByRole("region", { name: "Bots" })).toHaveFocus());
    expect(screen.getByText("rows")).toBeInTheDocument();
  });

  // A failure belongs to its read: another key's read (a team switched to)
  // is loading, not the old failure "trying again".
  it("shows another key's read as its own, not the old failure", async () => {
    function Keyed({ id }: { id: string }) {
      const q = useQuery({
        queryKey: ["bots", id],
        queryFn: () =>
          id === "a"
            ? Promise.reject(new ApiError(500, "a is down"))
            : new Promise<{ items: number[] }>(() => {}),
      });
      return (
        <Settled query={q} what="the bots" loading="Loading bots">
          {() => <p>rows</p>}
        </Settled>
      );
    }
    const c = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const { rerender } = render(
      <QueryClientProvider client={c}>
        <Keyed id="a" />
      </QueryClientProvider>,
    );
    await screen.findByText(/a is down/);
    rerender(
      <QueryClientProvider client={c}>
        <Keyed id="b" />
      </QueryClientProvider>,
    );
    expect(await screen.findByRole("status", { name: "Loading bots" })).toBeInTheDocument();
    expect(screen.queryByText(/a is down/)).toBeNull();
    expect(screen.queryByRole("button", { name: /try again/i })).toBeNull();
  });
});
