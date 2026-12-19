import { describe, expect, it } from "vitest";

import { clampBytes } from "@/lib/text";

describe("clampBytes", () => {
  it("leaves text within the limit as it is", () => {
    expect(clampBytes("a".repeat(200), 200)).toBe("a".repeat(200));
  });

  it("cuts at the limit in bytes, never inside a character", () => {
    // 67 three-byte characters are 201 bytes: 66 fit.
    expect(clampBytes("界".repeat(67), 200)).toBe("界".repeat(66));
    // A four-byte emoji that would cross the limit is left out whole.
    expect(clampBytes(`${"a".repeat(198)}🙂`, 200)).toBe("a".repeat(198));
  });
});
