import { describe, expect, it } from "vitest";

import { isSend } from "./send-key";

describe("isSend", () => {
  it("sends on Ctrl+Enter and ⌘+Enter, and Enter alone is a new line", () => {
    const k = (key: string, mod: Partial<{ metaKey: boolean; ctrlKey: boolean }> = {}) => ({
      key,
      metaKey: false,
      ctrlKey: false,
      ...mod,
    });
    expect(isSend(k("Enter", { ctrlKey: true }))).toBe(true);
    expect(isSend(k("Enter", { metaKey: true }))).toBe(true);
    expect(isSend(k("Enter"))).toBe(false);
    expect(isSend(k("a", { ctrlKey: true }))).toBe(false);
  });
});
