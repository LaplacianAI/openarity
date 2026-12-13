import { describe, expect, it } from "vitest";

import { type Conversation, empty } from "./session-stream";
import {
  choiceKey,
  labelsOf,
  numeric,
  openField,
  parseSurface,
  words,
  writtenSince,
} from "./surface";

const surface = (components: unknown[], dataModel?: unknown) => ({
  version: "1.0",
  createSurface: { surfaceId: "c1", components, ...(dataModel ? { dataModel } : {}) },
});

describe("parseSurface", () => {
  it("reads every part of the catalogue into its tree", () => {
    const s = parseSurface(
      surface([
        { id: "root", component: "Column", children: ["t", "r", "card", "l", "d", "tab", "pick"] },
        { id: "t", component: "Text", text: "Spent", variant: "caption" },
        { id: "r", component: "Row", children: ["t"] },
        { id: "card", component: "Card", child: "t" },
        { id: "l", component: "List", children: ["t"] },
        { id: "d", component: "Divider" },
        {
          id: "tab",
          component: "Table",
          columns: ["Agent", "Spent"],
          rows: [["Triage", 12, true]],
        },
        {
          id: "pick",
          component: "ChoicePicker",
          label: "Pause?",
          variant: "multipleSelection",
          options: [{ label: "Yes", value: "y" }],
        },
      ]),
    );
    const root = s?.root;
    expect(root?.kind).toBe("column");
    if (root?.kind !== "column") return;
    expect(root.children.map((p) => p.kind)).toEqual([
      "text",
      "row",
      "card",
      "list",
      "divider",
      "table",
      "choice",
    ]);
    expect(root.children[0]).toEqual({ kind: "text", text: "Spent", caption: true });
    expect(root.children[5]).toEqual({
      kind: "table",
      columns: ["Agent", "Spent"],
      rows: [["Triage", "12", "true"]],
    });
    expect(s?.asks).toEqual({
      kind: "choice",
      label: "Pause?",
      options: [{ label: "Yes", value: "y" }],
      multi: true,
    });
  });

  it("reads a binding from the data model, and one that finds nothing as nothing", () => {
    const s = parseSurface(
      surface(
        [
          { id: "root", component: "Column", children: ["a", "b", "c"] },
          { id: "a", component: "Text", text: { "@path": "/who/name" } },
          { id: "b", component: "Text", text: { "@path": "/a~1b" } },
          { id: "c", component: "Text", text: { "@path": "/missing" } },
        ],
        { who: { name: "Asha" }, "a/b": 3 },
      ),
    );
    expect(words(s?.root ?? null)).toBe("Asha\n3");
  });

  it("asks with a field", () => {
    const s = parseSurface(surface([{ id: "root", component: "TextField", label: "When?" }]));
    expect(s?.asks).toEqual({ kind: "field", label: "When?" });
  });

  it("keeps a part it does not know as its words", () => {
    const s = parseSurface(
      surface([{ id: "root", component: "Slider", label: "Volume", hint: { "@path": "/h" } }], {
        h: "loud",
      }),
    );
    expect(s?.root).toEqual({ kind: "unknown", words: "Volume\nloud" });
  });

  it("draws nothing for a loop, a missing root or a tree too deep, rather than hanging", () => {
    expect(
      parseSurface(
        surface([
          { id: "root", component: "Column", children: ["a"] },
          { id: "a", component: "Column", children: ["root"] },
        ]),
      )?.root,
    ).toEqual({ kind: "column", children: [{ kind: "column", children: [] }] });
    expect(parseSurface(surface([{ id: "x", component: "Divider" }]))?.root).toBeNull();
    const deep = Array.from({ length: 12 }, (_, i) => ({
      id: i === 0 ? "root" : `n${i}`,
      component: "Card",
      child: `n${i + 1}`,
    }));
    expect(JSON.stringify(parseSurface(surface(deep))?.root).match(/card/g)?.length).toBe(8);
  });

  it("is null for anything that is not a createSurface", () => {
    expect(parseSurface(null)).toBeNull();
    expect(parseSurface({ createSurface: {} })).toBeNull();
    expect(parseSurface("text")).toBeNull();
  });
});

describe("the helpers", () => {
  it("names the labels chosen by their values, and keeps a value it no longer offers", () => {
    const choice = {
      kind: "choice" as const,
      label: "",
      multi: true,
      options: [
        { label: "Yes", value: "y" },
        { label: "No", value: "n" },
      ],
    };
    expect(labelsOf(choice, ["n", "y", "z"])).toEqual(["No", "Yes", "z"]);
  });

  it("sets a column of numbers alone flush right", () => {
    const rows = [
      ["Northwind", "$11,960", "3 weeks"],
      ["Fabrikam", "10.4k", ""],
    ];
    expect([0, 1, 2].map((i) => numeric(rows, i))).toEqual([false, true, false]);
  });

  it("keys a choice by its surface, with no colon", () => {
    expect(choiceKey("r1:7")).toBe("choice-r1-7");
  });

  it("names the composer for the newest field until someone writes", () => {
    const field = {
      runId: "r1",
      toolCallId: "c1",
      agent: "hub",
      surface: "r1:3",
      spec: surface([{ id: "root", component: "TextField", label: "When?" }]),
      at: "2026-12-13T10:00:00Z",
    };
    const run = { id: "r1", shown: [field] } as unknown as Conversation["runs"][string];
    const c: Conversation = { ...empty, runs: { r1: run } };
    expect(openField(c)).toBe("When?");
    const later = {
      id: "m1",
      userId: "u",
      text: "Friday",
      files: [],
      at: "2026-12-13T10:01:00Z",
      pending: false,
      readBy: null,
      choice: null,
    };
    expect(openField({ ...c, said: { m1: later } })).toBeNull();
  });

  it("clips a long question to a label the composer can carry", () => {
    const long = `${"Which of these ".repeat(20)}dates?`;
    const run = {
      id: "r1",
      shown: [
        {
          runId: "r1",
          toolCallId: "c1",
          agent: "hub",
          surface: "r1:3",
          spec: surface([{ id: "root", component: "TextField", label: long }]),
          at: "2026-12-13T10:00:00Z",
        },
      ],
    } as unknown as Conversation["runs"][string];
    const label = openField({ ...empty, runs: { r1: run } }) ?? "";
    expect(label.length).toBe(120);
    expect(label.endsWith("…")).toBe(true);
  });
});

describe("time", () => {
  // The brain trims a fraction's trailing zeros: "…:05Z" comes before
  // "…:05.5Z", though it sorts after it as text.
  it("reads a message half a second after a field as written since it", () => {
    const said = {
      id: "m1",
      userId: "u",
      text: "Friday",
      files: [],
      at: "2026-12-13T10:00:05.5Z",
      pending: false,
      readBy: null,
      choice: null,
    };
    const c: Conversation = { ...empty, said: { m1: said } };
    expect(writtenSince(c, "2026-12-13T10:00:05Z")).toBe(true);
    expect(writtenSince(c, "2026-12-13T10:00:06Z")).toBe(false);
  });
});
