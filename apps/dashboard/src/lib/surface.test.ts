import { describe, expect, it } from "vitest";

import { type Conversation, empty, type RunTurn, type Shown } from "./session-stream";
import {
  choiceKey,
  elsewhereText,
  labelsOf,
  numeric,
  openField,
  parseSurface,
  type Reader,
  writtenSince,
} from "./surface";

const surface = (components: unknown[], dataModel?: unknown) => ({
  version: "1.0",
  createSurface: { surfaceId: "c1", components, ...(dataModel ? { dataModel } : {}) },
});

/** A finished run that showed these surfaces and did nothing else. */
const runWith = (shown: Shown[]): RunTurn => ({
  id: "r1",
  agent: "hub",
  parent: null,
  status: "succeeded",
  startedAt: "2026-12-13T09:59:00Z",
  endedAt: "2026-12-13T10:02:00Z",
  steps: [],
  children: [],
  output: "",
  error: "",
  waiting: null,
  requests: [],
  files: [],
  told: [],
  handed: [],
  questions: [],
  shown,
  apps: [],
});

const fieldShown = (label: string): Shown => ({
  runId: "r1",
  toolCallId: "c1",
  agent: "hub",
  surface: "r1:3",
  spec: surface([{ id: "root", component: "TextField", label }]),
  at: "2026-12-13T10:00:00Z",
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
    expect(s?.root).toEqual({
      kind: "column",
      children: [
        { kind: "text", text: "Asha", caption: false },
        { kind: "text", text: "3", caption: false },
        { kind: "text", text: "", caption: false },
      ],
    });
  });

  it("indexes an array only as RFC 6901 writes an index", () => {
    const text = (path: string) => {
      const s = parseSurface(
        surface([{ id: "root", component: "Text", text: { "@path": path } }], {
          xs: ["zero", "one"],
        }),
      );
      return s?.root?.kind === "text" ? s.root.text : null;
    };
    expect(text("/xs/0")).toBe("zero");
    expect(text("/xs/1")).toBe("one");
    for (const odd of ["/xs/", "/xs/ 1", "/xs/1e0", "/xs/01", "/xs/-1", "/xs/+1"]) {
      expect(text(odd), odd).toBe("");
    }
  });

  it("reads a stored message once, however often it is drawn", () => {
    const spec = surface([{ id: "root", component: "Divider" }]);
    expect(parseSurface(spec)).toBe(parseSurface(spec));
  });

  it("asks with the first choice or field in the order drawn", () => {
    const s = parseSurface(
      surface([
        { id: "root", component: "Column", children: ["card", "f"] },
        { id: "card", component: "Card", child: "pick" },
        { id: "pick", component: "ChoicePicker", label: "Pick", options: [] },
        { id: "f", component: "TextField", label: "Why?" },
      ]),
    );
    expect(s?.asks).toMatchObject({ kind: "choice", label: "Pick" });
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

  it("reads a part it does not know within a budget, however often its data names one list", () => {
    // 700 pointers to a list of 700 pointers to it, four deep: without a
    // budget, 700⁴ values to read.
    const loop = Array.from({ length: 700 }, () => ({ "@path": "/l" }));
    const start = performance.now();
    const s = parseSurface(
      surface([{ id: "root", component: "Gauge", title: "Big", stops: { "@path": "/l" } }], {
        l: loop,
      }),
    );
    expect(performance.now() - start).toBeLessThan(1000);
    expect(s?.root).toEqual({ kind: "unknown", words: "Big" });
  });

  it("keeps the lists and numbers of a part it does not know, read from the data model too", () => {
    const s = parseSurface(
      surface(
        [
          {
            id: "root",
            component: "Gauge",
            title: "Spend",
            stops: [10, 20],
            series: [{ name: "A", values: { "@path": "/v" } }],
            nested: { a: { b: { c: { d: { e: "too deep" } } } } },
          },
        ],
        { v: [1, 2.5] },
      ),
    );
    expect(s?.root).toEqual({ kind: "unknown", words: "Spend\n10, 20\nA 1, 2.5" });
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

  it("sets numbers right in every usual form, and nothing that only holds digits", () => {
    const one = (v: string) => numeric([[v]], 0);
    for (const n of ["12", "-3.5", "1,234", "$1,234.50", "€ 12", "12%", "(40)", "−7", "2.5M"]) {
      expect(one(n), n).toBe(true);
    }
    for (const t of [
      "555 1234",
      "10 20",
      "1.2.3",
      "12,34",
      "1,2,3",
      "1.234,5",
      "3 weeks",
      "v2",
      "1-2",
      "(40",
      "40)",
      "-(40)",
    ]) {
      expect(one(t), t).toBe(false);
    }
  });

  it("keys a choice by its surface, with no colon", () => {
    expect(choiceKey("r1:7")).toBe("choice-r1-7");
  });

  it("names the composer for the newest field until someone writes", () => {
    const c: Conversation = { ...empty, runs: { r1: runWith([fieldShown("When?")]) } };
    expect(openField(c)).toEqual({
      label: "When?",
      id: "r1:c1",
      runId: "r1",
      at: "2026-12-13T10:00:00Z",
    });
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
    const label = openField({ ...empty, runs: { r1: runWith([fieldShown(long)]) } })?.label ?? "";
    expect(label.length).toBe(120);
    expect(label.endsWith("…")).toBe(true);
  });

  it("never clips an emoji in half", () => {
    // 118 letters, then an emoji of two UTF-16 units where the cut falls.
    const long = `${"a".repeat(118)}🙂${"b".repeat(10)}`;
    const label = openField({ ...empty, runs: { r1: runWith([fieldShown(long)]) } })?.label ?? "";
    expect(label).toBe(`${"a".repeat(118)}🙂…`);
    // No lone half of a pair: every high surrogate is followed by a low one.
    expect(label).not.toMatch(/[\uD800-\uDBFF](?![\uDC00-\uDFFF])/);
  });

  it("answers the newer of two fields shown in the same millisecond", () => {
    const at = (field: Shown, when: string, call: string): Shown => ({
      ...field,
      toolCallId: call,
      at: when,
    });
    const c: Conversation = {
      ...empty,
      runs: {
        r1: runWith([
          at(fieldShown("Earlier?"), "2026-12-13T10:00:00.1234Z", "c1"),
          at(fieldShown("Later?"), "2026-12-13T10:00:00.12345Z", "c2"),
        ]),
      },
    };
    expect(openField(c)?.label).toBe("Later?");
    const said = {
      id: "m1",
      userId: "u",
      text: "Friday",
      files: [],
      at: "2026-12-13T10:00:00.123451Z",
      pending: false,
      readBy: null,
      choice: null,
    };
    expect(writtenSince({ ...c, said: { m1: said } }, "2026-12-13T10:00:00.12345Z")).toBe(true);
  });

  it("never clips a flag or a family joined by ZWJ in half", () => {
    for (const whole of ["🇮🇳", "👩‍👩‍👧"]) {
      const long = `${"a".repeat(118)}${whole}${"b".repeat(10)}`;
      const label = openField({ ...empty, runs: { r1: runWith([fieldShown(long)]) } })?.label ?? "";
      expect(label, whole).toBe(`${"a".repeat(118)}${whole}…`);
    }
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

describe("what someone who cannot answer reads", () => {
  const reader = (r: Partial<Reader>): Reader => ({
    known: true,
    held: "dashboard",
    place: "",
    mine: false,
    ended: false,
    owner: "meera@team.test",
    ...r,
  });
  it.each<[string, Partial<Reader>, string]>([
    ["nothing until it is known", { known: false, held: "nowhere" }, ""],
    ["nothing for a channel not found", { held: "unknown" }, ""],
    ["that no chat holds it", { held: "nowhere" }, "This conversation has no chat to answer in."],
    [
      "where a channel's is answered",
      { held: "channel", place: "Slack" },
      "Waiting for an answer in Slack. It can be answered only there.",
    ],
    [
      "that a channel's was not answered, once the run ended",
      { held: "channel", place: "Slack", ended: true },
      "Not answered yet. It can be answered only in Slack.",
    ],
    ["what it takes, in their own", { mine: true }, "Answering takes run:write."],
    [
      "whose it is, in another member's",
      {},
      "Waiting for meera@team.test. It can be answered only in their conversation.",
    ],
    [
      "that another member's was not answered, once the run ended",
      { ended: true },
      "Not answered yet. Only meera@team.test can answer, in their conversation.",
    ],
    [
      "the person, when their name is not known",
      { owner: null },
      "Waiting for the person this conversation is with. " +
        "It can be answered only in their conversation.",
    ],
  ])("says %s", (_, r, want) => {
    expect(elsewhereText(reader(r), "run:write")).toBe(want);
  });
});
