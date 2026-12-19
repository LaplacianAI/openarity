import { expect, it } from "vitest";

import { stubScroll } from "@/test/helpers";

// The setup gives jsdom a scrollIntoView; stubbing it gives it back after.
it("stubs the scroll, then gives back the setup's own", () => {
  const setup = Element.prototype.scrollIntoView;
  const restore = stubScroll();
  expect(Element.prototype.scrollIntoView).not.toBe(setup);
  restore();
  expect(Element.prototype.scrollIntoView).toBe(setup);
});
