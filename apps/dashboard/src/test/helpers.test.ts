import { describe, expect, it } from "vitest";

import { stubScroll } from "@/test/helpers";

// The setup gives jsdom a scrollIntoView; a test that stubs it gives it back.
describe("stubbing the scroll", () => {
  const setup = Element.prototype.scrollIntoView;

  it("stubs it for the test", () => {
    stubScroll();
    expect(Element.prototype.scrollIntoView).not.toBe(setup);
  });

  it("leaves the setup's own after it", () => {
    expect(Element.prototype.scrollIntoView).toBe(setup);
    expect(typeof Element.prototype.scrollIntoView).toBe("function");
  });
});
