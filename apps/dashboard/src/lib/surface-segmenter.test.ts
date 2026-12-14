import { afterEach, describe, expect, it, vi } from "vitest";

import { type Conversation, empty } from "./session-stream";

const real = Intl.Segmenter;

afterEach(() => {
  Object.defineProperty(Intl, "Segmenter", { value: real, configurable: true, writable: true });
  vi.resetModules();
});

describe("a browser without Intl.Segmenter", () => {
  it("still loads, and clips a label by code point", async () => {
    Object.defineProperty(Intl, "Segmenter", {
      value: undefined,
      configurable: true,
      writable: true,
    });
    vi.resetModules();
    const { openField } = await import("./surface");
    const label = `${"a".repeat(118)}🙂${"b".repeat(10)}`;
    const shown = {
      runId: "r1",
      toolCallId: "c1",
      agent: "hub",
      surface: "r1:3",
      spec: {
        createSurface: { components: [{ id: "root", component: "TextField", label }] },
      },
      at: "2026-12-13T10:00:00Z",
    };
    const c = {
      ...empty,
      runs: { r1: { id: "r1", shown: [shown] } },
    } as unknown as Conversation;
    expect(openField(c)?.label).toBe(`${"a".repeat(118)}🙂…`);
  });
});
