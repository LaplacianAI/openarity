import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

import { domain, labelled, number, tickLabels, ticks } from "@/lib/chart";

// A chart reads the same here and in the picture the brain draws for a chat.
// The two share no code, so BRAND.md's "Chart numbers" table is the case list
// both apps' tests read: a change on one side that the other does not make
// fails one of them.
const brand = readFileSync(join(process.cwd(), "../../BRAND.md"), "utf8");
const rows = [
  ...brand.matchAll(/^\|`(number|tickLabels|domain|ticks|labelled)`\|`([^`]*)`\|`([^`]*)`\|/gm),
].map(([, kind = "", input = "", reads = ""]) => ({ kind, input, reads }));

function read(kind: string, values: number[]): string {
  const [a = Number.NaN, b = Number.NaN] = values;
  switch (kind) {
    case "number":
      return number(a);
    case "tickLabels":
      return tickLabels(values).join(" ");
    case "domain":
      return domain([values]).join(" ");
    case "ticks":
      return ticks(a, b).join(" ");
    default:
      return labelled(a, b).join(" ");
  }
}

describe("BRAND.md's chart numbers", () => {
  it.each(["number", "tickLabels", "domain", "ticks", "labelled"])("holds %s cases", (kind) => {
    expect(rows.filter((r) => r.kind === kind).length).toBeGreaterThanOrEqual(4);
  });

  it.each(rows)("$kind $input reads $reads", ({ kind, input, reads }) => {
    expect(read(kind, input.split(" ").map(Number))).toBe(reads);
  });
});
