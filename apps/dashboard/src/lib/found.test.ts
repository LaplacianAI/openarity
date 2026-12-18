import { readFileSync } from "node:fs";
import { join } from "node:path";

import { renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { FOUND_ANIMATION, markFound, useFoundApp } from "./found";

afterEach(() => {
  vi.restoreAllMocks();
  document.body.replaceChildren();
});

/** An animation ending, as a browser sends it: from where it ran, bubbling. */
function ended(on: Element, name: string) {
  const e = new Event("animationend", { bubbles: true }) as AnimationEvent;
  Object.defineProperty(e, "animationName", { value: name });
  on.dispatchEvent(e);
}

describe("markFound", () => {
  it("keeps the mark until its own animation ends, not one of what it holds or another of its own", () => {
    const el = document.createElement("li");
    const inside = document.createElement("span");
    el.append(inside);
    document.body.append(el);
    markFound(el);
    ended(inside, FOUND_ANIMATION);
    expect(el).toHaveAttribute("data-found");
    ended(el, "enter");
    expect(el).toHaveAttribute("data-found");
    ended(el, FOUND_ANIMATION);
    expect(el).not.toHaveAttribute("data-found");
    // Found again later: marked again, and cleared again.
    markFound(el);
    expect(el).toHaveAttribute("data-found");
    ended(el, FOUND_ANIMATION);
    expect(el).not.toHaveAttribute("data-found");
  });

  it("takes focus only when asked, without a second scroll", () => {
    const el = document.createElement("li");
    document.body.append(el);
    const focus = vi.spyOn(el, "focus");
    markFound(el);
    expect(focus).not.toHaveBeenCalled();
    markFound(el, { focus: true });
    expect(document.activeElement).toBe(el);
    expect(el.tabIndex).toBe(-1);
    expect(focus).toHaveBeenCalledWith({ preventScroll: true });
  });

  it("takes focus from nobody: what the reader or the page focused keeps it", () => {
    const field = document.createElement("textarea");
    const button = document.createElement("button");
    const el = document.createElement("li");
    document.body.append(field, button, el);
    for (const at of [field, button]) {
      at.focus();
      markFound(el, { focus: true });
      expect(document.activeElement).toBe(at);
      expect(el).toHaveAttribute("data-found");
    }
    // Nothing focused, the page itself has it: the found one takes it.
    button.blur();
    expect(document.activeElement).toBe(document.body);
    markFound(el, { focus: true });
    expect(document.activeElement).toBe(el);
  });

  it("brings a line to the middle, and what asks for it to its head", () => {
    const el = document.createElement("li");
    document.body.append(el);
    const scroll = vi.spyOn(el, "scrollIntoView");
    markFound(el);
    expect(scroll).toHaveBeenLastCalledWith(expect.objectContaining({ block: "center" }));
    markFound(el, { block: "start" });
    expect(scroll).toHaveBeenLastCalledWith(expect.objectContaining({ block: "start" }));
  });

  it("names the animation styles.css runs, so the mark can clear", () => {
    // Beside this file, so it reads the same from any working directory.
    const css = readFileSync(join(__dirname, "../styles.css"), "utf8");
    expect(css).toContain(`@keyframes ${FOUND_ANIMATION} {`);
    expect(css).toMatch(new RegExp(`\\[data-found\\] \\{\\s*animation: ${FOUND_ANIMATION} `));
  });
});

describe("useFoundApp", () => {
  function item() {
    const el = document.createElement("li");
    document.body.append(el);
    return el;
  }

  it("finds a screen once a page, and each other screen a link names after it", () => {
    const held = { ref: null as string | null };
    const onFound = vi.fn();
    const { result, rerender } = renderHook(({ ref }) => useFoundApp(ref, held, onFound), {
      initialProps: { ref: "a" as string | undefined },
    });
    const a = item();
    const scroll = vi.spyOn(a, "scrollIntoView");
    result.current?.attach(a);
    expect(a).toHaveAttribute("data-found");
    // A screen grows once found, so its head is what is brought into view.
    expect(scroll).toHaveBeenCalledWith(expect.objectContaining({ block: "start" }));
    expect(document.activeElement).toBe(a);
    expect(onFound).toHaveBeenCalledTimes(1);
    // Drawn again (a tab or the layout changed): not found again.
    const again = item();
    result.current?.attach(again);
    expect(again).not.toHaveAttribute("data-found");
    // Another link, then the first again: each found.
    rerender({ ref: "b" });
    const b = item();
    result.current?.attach(b);
    expect(b).toHaveAttribute("data-found");
    rerender({ ref: "a" });
    const back = item();
    result.current?.attach(back);
    expect(back).toHaveAttribute("data-found");
    expect(onFound).toHaveBeenCalledTimes(3);
  });

  it("keeps one attach while nothing changes, and none without a screen", () => {
    const held = { ref: null };
    const onFound = () => {};
    const { result, rerender } = renderHook(({ ref }) => useFoundApp(ref, held, onFound), {
      initialProps: { ref: "a" as string | undefined },
    });
    const first = result.current;
    rerender({ ref: "a" });
    expect(result.current).toBe(first);
    rerender({ ref: undefined });
    expect(result.current).toBeUndefined();
  });
});
