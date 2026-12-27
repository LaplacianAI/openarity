import { webcrypto } from "node:crypto";
import "@testing-library/jest-dom/vitest";
import { cleanup, configure } from "@testing-library/react";
import { afterEach } from "vitest";

import { forgetKeptAnswerers } from "@/lib/answerer";

// React Testing Library does not unmount between tests on its own, so a
// component left mounted keeps its timers, its listeners and its fetch in
// flight — which surfaces later as a different test failing for no reason.
afterEach(cleanup);

// The answerer chosen last is read from localStorage once and kept; a test
// that clears localStorage starts the next from nothing kept.
afterEach(forgetKeptAnswerers);

// A page test waits for a split chunk, a few fake responses and a render.
// A second is plenty on a quiet machine and not on a loaded CI runner or
// under coverage, where the same test then fails for no reason it can name.
configure({ asyncUtilTimeout: 5000 });

// jsdom ships getRandomValues but not SubtleCrypto, and PKCE needs the digest.
// Node's own implementation is the same algorithm the browser would use, so
// the tests exercise the real code path rather than a stub of it.
if (!globalThis.crypto?.subtle) {
  Object.defineProperty(globalThis, "crypto", { value: webcrypto, configurable: true });
}

// jsdom does not implement scrolling, and the router scrolls to the top on
// every navigation; without this each one logs "Not implemented".
window.scrollTo = () => {};

// jsdom has no layout, so no ResizeObserver either. Radix measures a
// switch's thumb with one; a size that never changes is what jsdom would
// report anyway.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
};

// Nor an IntersectionObserver: with no layout, everything is on screen.
globalThis.IntersectionObserver ??= class {
  constructor(private readonly said: IntersectionObserverCallback) {}
  observe() {
    this.said([{ isIntersecting: true } as IntersectionObserverEntry], this as never);
  }
  unobserve() {}
  disconnect() {}
} as never;

// jsdom does not scroll, and a Radix select scrolls its highlighted option
// into view as it opens.
Element.prototype.scrollIntoView ??= () => {};
