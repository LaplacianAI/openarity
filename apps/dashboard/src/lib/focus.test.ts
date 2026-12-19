import { describe, expect, it } from "vitest";

import { ancestorsOf, landingFor } from "@/lib/focus";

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
