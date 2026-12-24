import { createRootRoute, createRoute } from "@tanstack/react-router";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { showAt } from "@/test/brain";

const { default: Gallery } = await import("@/gallery");

/**
 * The gallery in a router, as the app shows it: the conversation's links and
 * its composer need one.
 */
async function open() {
  const route = createRoute({
    getParentRoute: () => createRootRoute(),
    path: "/ui/_gallery",
    component: Gallery,
  });
  showAt("/ui/_gallery", [["/ui/_gallery", route]]);
  await screen.findByRole("heading", { level: 2, name: "Buttons" });
}

describe("the states gallery", () => {
  // Each section is where its component's states are reviewed; one that
  // stops rendering is a state the redesign is no longer judged on.
  it("shows every shared component", async () => {
    await open();

    for (const name of [
      "Buttons",
      "Fields",
      "Page header",
      "Entry page",
      "Block states",
      "Load more",
      "Marks",
      "Status",
      "Facts",
      "Code",
      "Switches",
      "Hand-overs",
      "Table",
      "Sheet",
      "Read-only note",
      "Loading",
      "Markdown",
      "Dialog",
      "Run",
      "Script",
      "Conversation",
    ]) {
      expect(screen.getByRole("heading", { level: 2, name })).toBeInTheDocument();
    }
  });

  // Four variants and no more; each shown enabled, disabled and busy.
  it("shows each button variant enabled, disabled and loading", async () => {
    await open();

    const buttons = screen.getByRole("region", { name: "Buttons" });
    for (const variant of ["default", "outline", "ghost", "destructive"]) {
      const [enabled, disabled, loading] = within(buttons).getAllByRole("button", {
        name: variant,
      });
      expect(enabled).toBeEnabled();
      expect(disabled).toBeDisabled();
      // Busy keeps its name for a screen reader, and takes no second press.
      expect(loading).toHaveAttribute("aria-busy", "true");
      expect(loading).toBeDisabled();
    }
  });

  it("opens its dialog on demand rather than over the page", async () => {
    await open();

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Open the dialog" }));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
  });

  // The run's states that no seeded team holds at will: still running, with
  // a call answered and folded, one failed and open, and one waiting.
  it("shows a running run with each state of a call", async () => {
    await open();

    const run = screen.getByRole("region", { name: "Run" });
    expect(within(run).getByText("Live")).toBeInTheDocument();
    expect(
      within(run).getByRole("button", { name: "Cancel the run of ops-lead" }),
    ).toBeInTheDocument();
    const calls = Array.from(run.querySelectorAll<HTMLElement>("[data-call]"));
    expect(calls.map((c) => c.dataset.state)).toEqual(["done", "failed", "pending"]);
    expect(calls[0]?.querySelector("details")).not.toHaveAttribute("open");
    expect(calls[1]?.querySelector("details")).toHaveAttribute("open");
  });

  // What a screen is for is read on request, not above every visit's work.
  it("keeps a page's explanation behind What is this?", async () => {
    await open();
    const region = screen.getByRole("region", { name: "Page header" });
    expect(within(region).queryByText(/long enough to wrap twice/)).toBeNull();
    await userEvent.click(within(region).getByRole("button", { name: "What is Agents?" }));
    expect(await screen.findByRole("dialog")).toHaveTextContent(/long enough to wrap twice/);
  });

  it("needs no brain", async () => {
    const calls: unknown[] = [];
    const real = globalThis.fetch;
    globalThis.fetch = ((...args: unknown[]) => {
      calls.push(args);
      return real(...(args as Parameters<typeof fetch>));
    }) as typeof fetch;
    try {
      await open();
      expect(calls).toEqual([]);
    } finally {
      globalThis.fetch = real;
    }
  });

  // Every way a script ends, then the longest a model can make one.
  it("shows a script in each state, and its worst case", async () => {
    await open();
    const section = screen.getByRole("region", { name: "Script" });
    const states = () =>
      Array.from(section.querySelectorAll<HTMLElement>('[data-call="run_code"]')).map(
        (c) => c.dataset.state,
      );
    expect(states()).toEqual([
      "ran",
      "failed",
      "ran out of time",
      "hit a limit",
      "waiting",
      "running",
    ]);

    await userEvent.click(within(section).getByRole("switch", { name: /Worst case/ }));
    expect(states()).toEqual(["ran"]);
    const card = section.querySelector('[data-call="run_code"]') as HTMLElement;
    expect(within(card).getByRole("list", { name: "The script's calls" }).children).toHaveLength(
      50,
    );
    expect(within(card).getByText(/^The script, \d{3} lines$/)).toBeInTheDocument();
  });
});
