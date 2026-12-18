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
    el.remove();
  });

  it("takes focus only when asked, without scrolling again", () => {
    const el = document.createElement("li");
    document.body.append(el);
    markFound(el);
    expect(document.activeElement).not.toBe(el);
    markFound(el, { focus: true });
    expect(document.activeElement).toBe(el);
    expect(el.tabIndex).toBe(-1);
    el.remove();
  });

  it("leaves focus where the reader or the page put it", () => {
    const field = document.createElement("textarea");
    const el = document.createElement("li");
    document.body.append(field, el);
    field.focus();
    markFound(el, { focus: true });
    expect(document.activeElement).toBe(field);
    expect(el).toHaveAttribute("data-found");
  });

  it("focuses without a second scroll", () => {
    const el = document.createElement("li");
    document.body.append(el);
    const focus = vi.spyOn(el, "focus");
    markFound(el, { focus: true });
    expect(focus).toHaveBeenCalledWith({ preventScroll: true });
  });

  it("brings a tall screen's head into view, and a short one to the middle", () => {
    const el = document.createElement("li");
    document.body.append(el);
    const scroll = vi.spyOn(el, "scrollIntoView");
    markFound(el);
    expect(scroll).toHaveBeenLastCalledWith(expect.objectContaining({ block: "center" }));
    vi.spyOn(el, "getBoundingClientRect").mockReturnValue({
      height: window.innerHeight,
    } as DOMRect);
    markFound(el);
    expect(scroll).toHaveBeenLastCalledWith(expect.objectContaining({ block: "start" }));
  });

  it("names the animation styles.css runs, so the mark can clear", () => {
    const css = readFileSync(join(process.cwd(), "src/styles.css"), "utf8");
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
    result.current?.attach(a);
    expect(a).toHaveAttribute("data-found");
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
