import { describe, expect, it } from "vitest";

import { FOUND_ANIMATION, markFound } from "./found";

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
});
