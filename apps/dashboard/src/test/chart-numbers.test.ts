import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

import { number, tickLabels } from "@/lib/chart";

// A chart reads the same here and in the picture the brain draws for a chat.
// The two share no code, so BRAND.md's "Chart numbers" table is the case list
// both apps' tests read: a change on one side that the other does not make
// fails one of them.
const brand = readFileSync(join(process.cwd(), "../../BRAND.md"), "utf8");
const rows = [...brand.matchAll(/^\|`(number|ticks)`\|`([^`]*)`\|`([^`]*)`\|/gm)].map(
  ([, kind = "", input = "", reads = ""]) => ({ kind, input, reads }),
);

describe("BRAND.md's chart numbers", () => {
  it("holds the cases", () => {
    expect(rows.length).toBeGreaterThanOrEqual(20);
  });

  it.each(rows)("$kind $input reads $reads", ({ kind, input, reads }) => {
    const values = input.split(" ").map(Number);
    const got = kind === "number" ? number(values[0] ?? Number.NaN) : tickLabels(values).join(" ");
    expect(got).toBe(reads);
  });
});
