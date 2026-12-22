import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { Time } from "@/components/facts";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";

function show(trigger: React.ReactElement) {
  render(
    <TooltipProvider>
      <Tooltip>
        <TooltipTrigger asChild>{trigger}</TooltipTrigger>
        <TooltipContent>how it counts</TooltipContent>
      </Tooltip>
      <p>elsewhere</p>
    </TooltipProvider>,
  );
  const user = userEvent.setup();
  return {
    user,
    tap: (text: string) => user.pointer({ keys: "[TouchA]", target: screen.getByText(text) }),
  };
}

describe("a tooltip on a touch screen", () => {
  it("opens on a tap and shuts on the next", async () => {
    const { tap } = show(<span>Budget</span>);

    await tap("Budget");
    expect(screen.getByRole("tooltip")).toHaveTextContent("how it counts");

    await tap("Budget");
    expect(screen.queryByRole("tooltip")).toBeNull();
  });

  // A phone focuses after the finger lifts, so focus opens the tooltip before
  // the click arrives. user-event focuses earlier, so the order is made here.
  it("stays open when focus opens it just before the click", () => {
    // biome-ignore lint/a11y/noNoninteractiveTabindex: stands for a focusable fact
    show(<span tabIndex={0}>Budget</span>);
    const fact = screen.getByText("Budget");

    fireEvent.pointerDown(fact, { pointerType: "touch" });
    fireEvent.pointerUp(fact, { pointerType: "touch" });
    act(() => fact.focus());
    fireEvent.click(fact);

    expect(screen.getByRole("tooltip")).toHaveTextContent("how it counts");
  });

  it("shuts on a tap elsewhere", async () => {
    const { tap } = show(<span>Budget</span>);

    await tap("Budget");
    await tap("elsewhere");

    expect(screen.queryByRole("tooltip")).toBeNull();
  });

  it("stays shut over a button, whose tap does its own thing", async () => {
    const onClick = vi.fn();
    const { tap } = show(
      <button type="button" onClick={onClick}>
        Attach
      </button>,
    );

    await tap("Attach");

    expect(onClick).toHaveBeenCalledOnce();
    expect(screen.queryByRole("tooltip")).toBeNull();
  });

  it("stays shut over text inside a link", async () => {
    render(
      <TooltipProvider>
        <a href="#run">
          <Tooltip>
            <TooltipTrigger asChild>
              <span>4m ago</span>
            </TooltipTrigger>
            <TooltipContent>the exact time</TooltipContent>
          </Tooltip>
        </a>
      </TooltipProvider>,
    );

    await userEvent.setup().pointer({ keys: "[TouchA]", target: screen.getByText("4m ago") });

    expect(screen.queryByRole("tooltip")).toBeNull();
  });

  it("is not opened by a mouse click", async () => {
    const { user } = show(<span>Budget</span>);

    await user.click(screen.getByText("Budget"));

    expect(screen.queryByRole("tooltip")).toBeNull();
  });
});

it("a tap on a time in an openable row opens the row", async () => {
  const onOpen = vi.fn();
  const { container } = render(
    <TooltipProvider>
      <Table>
        <TableBody>
          <TableRow onOpen={onOpen}>
            <TableCell>
              <Time iso="2026-11-03T09:56:00Z" />
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </TooltipProvider>,
  );
  await userEvent
    .setup()
    .pointer({ keys: "[TouchA]", target: container.querySelector("time") as HTMLElement });
  expect(onOpen).toHaveBeenCalledOnce();
  expect(document.querySelector('[role="tooltip"]')).toBeNull();
});
