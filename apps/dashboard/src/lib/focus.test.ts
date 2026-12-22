import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { fireEvent } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import {
  ancestorsOf,
  focusFell,
  LANDING,
  landingFor,
  moveFocusTo,
  watchElsewhere,
} from "@/lib/focus";

function page(html: string): HTMLElement {
  document.body.innerHTML = html;
  return document.getElementById("from") as HTMLElement;
}

describe("where focus lands", () => {
  it("is the nearest named part around where the control was", () => {
    const from = page(
      `<main><section aria-label="Bots"><div><section aria-labelledby="h"><h2 id="h">Let in</h2><p id="from"></p></section></div></section></main>`,
    );
    expect(landingFor(ancestorsOf(from))?.getAttribute("aria-labelledby")).toBe("h");
  });

  it("passes over a part with no name", () => {
    const from = page(
      `<section aria-label="Bots"><section><div role="region"><p id="from"></p></div></section></section>`,
    );
    expect(landingFor(ancestorsOf(from))?.getAttribute("aria-label")).toBe("Bots");
  });

  it("takes a tab panel, a dialog or main as named", () => {
    for (const [outer, close] of [
      ['<div role="tabpanel">', "</div>"],
      ['<div role="dialog">', "</div>"],
      ["<main>", "</main>"],
    ]) {
      const from = page(`${outer}<div><p id="from"></p></div>${close}`);
      expect(landingFor(ancestorsOf(from))).toBe(document.body.firstElementChild);
    }
  });

  // Chosen once the page is drawn: a part gone with what was read is passed over.
  it("passes over a part no longer on the page", () => {
    const from = page(
      `<section aria-label="Bots"><section id="gone" aria-label="No bots"><p id="from"></p></section></section>`,
    );
    const around = ancestorsOf(from);
    document.getElementById("gone")?.remove();
    expect(landingFor(around)?.getAttribute("aria-label")).toBe("Bots");
  });

  it("is nowhere when nothing named stands", () => {
    const from = page(`<div><div><p id="from"></p></div></div>`);
    expect(landingFor(ancestorsOf(from))).toBeNull();
  });
});

describe("moving focus", () => {
  it("gives a control focus as it is", () => {
    document.body.innerHTML = `<button type="button">Load more</button>`;
    const button = document.querySelector("button") as HTMLElement;
    moveFocusTo(button);
    expect(button).toHaveFocus();
    expect(button).not.toHaveAttribute("tabindex");
    expect(button).not.toHaveAttribute(LANDING);
  });

  it("marks a landing only while it holds focus", () => {
    document.body.innerHTML = `<section aria-label="Bots"><p>rows</p></section><button>x</button>`;
    const section = document.querySelector("section") as HTMLElement;
    moveFocusTo(section);
    expect(section).toHaveFocus();
    expect(section).toHaveAttribute("tabindex", "-1");
    expect(section).toHaveAttribute(LANDING);
    (document.querySelector("button") as HTMLElement).focus();
    expect(section).not.toHaveAttribute("tabindex");
    expect(section).not.toHaveAttribute(LANDING);
  });

  it("stays marked while the window is left, and goes on holding focus", () => {
    document.body.innerHTML = `<section aria-label="Bots"><p>rows</p></section><button>x</button>`;
    const section = document.querySelector("section") as HTMLElement;
    moveFocusTo(section);
    // Leaving the window blurs the element, which is still the page's active one.
    fireEvent.blur(section);
    expect(section).toHaveAttribute("tabindex", "-1");
    expect(section).toHaveFocus();
    (document.querySelector("button") as HTMLElement).focus();
    expect(section).not.toHaveAttribute("tabindex");
    expect(section).not.toHaveAttribute(LANDING);
  });

  // It can't take focus: nothing is left marked on it.
  it("leaves nothing on a part that can't take focus", () => {
    document.body.innerHTML = "";
    const gone = document.createElement("section");
    moveFocusTo(gone);
    expect(gone).not.toHaveAttribute("tabindex");
    expect(gone).not.toHaveAttribute(LANDING);
    expect(focusFell()).toBe(true);
  });

  // The stylesheet draws no ring for a landing after a pointer, and keeps it for a keyboard.
  it("is named in the stylesheet, for a pointer only", () => {
    const css = readFileSync(resolve(__dirname, "../styles.css"), "utf8");
    expect(css).toContain(`[${LANDING}]:focus:not(:focus-visible)`);
  });
});

describe("watching for the person elsewhere", () => {
  it("calls on a press or a focus outside, never inside", () => {
    document.body.innerHTML = `<div id="own"><button id="in">in</button></div><button id="out">out</button>`;
    const own = document.getElementById("own");
    const then = vi.fn();
    const stop = watchElsewhere(() => own, then);
    fireEvent.pointerDown(document.getElementById("in") as HTMLElement);
    (document.getElementById("in") as HTMLElement).focus();
    expect(then).not.toHaveBeenCalled();
    fireEvent.pointerDown(document.getElementById("out") as HTMLElement);
    expect(then).toHaveBeenCalledOnce();
    (document.getElementById("out") as HTMLElement).focus();
    expect(then).toHaveBeenCalledTimes(2);
    stop();
    fireEvent.pointerDown(document.body);
    expect(then).toHaveBeenCalledTimes(2);
  });
});
