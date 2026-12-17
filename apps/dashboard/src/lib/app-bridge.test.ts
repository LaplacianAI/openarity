import { describe, expect, it, vi } from "vitest";

import type { CallToolResult } from "@/api/types";

import {
  AppHost,
  domainsOf,
  type Handlers,
  type HostContext,
  PROTOCOL_VERSION,
  proxyURL,
  textOf,
  webURL,
  wordsOf,
} from "./app-bridge";
import { MAX_DOMAINS, MAX_MESSAGE } from "./app-limits";
import { fallbackEmoji, shownStart, shownText } from "./shown-text";

const context: HostContext = {
  theme: "light",
  displayMode: "inline",
  availableDisplayModes: ["inline"],
  containerDimensions: { maxHeight: 720, width: 800 },
  locale: "en-GB",
  timeZone: "Asia/Kolkata",
  platform: "web",
  toolInfo: { id: "call_1", tool: { name: "plan_desks", inputSchema: { type: "object" } } },
};

const result: CallToolResult = { content: [{ type: "text", text: "Nine desks are free." }] };

/** A host whose posts are kept, with every handler a spy that can be set per test. */
function host(over: Partial<Handlers> = {}) {
  const posted: Record<string, unknown>[] = [];
  const handlers: Handlers = {
    page: vi.fn(() => "<p>planner</p>"),
    toolInput: vi.fn(() => ({ floor: 3 })),
    toolResult: vi.fn(() => result),
    callTool: vi.fn(async () => ({ content: [{ type: "text", text: "reserved" }] })),
    message: vi.fn(async () => true),
    openLink: vi.fn(async () => true),
    resize: vi.fn(),
    inline: vi.fn(),
    ...over,
  };
  const h = new AppHost((m) => posted.push(m as Record<string, unknown>), handlers, context);
  return { h, posted, handlers };
}

/** Lets the handlers' promises settle. */
const settle = () => new Promise((r) => setTimeout(r, 0));

describe("AppHost", () => {
  it("hands the proxy the page once, however often it says it is ready", () => {
    const { h, posted } = host();
    const ready = { jsonrpc: "2.0", method: "ui/notifications/sandbox-proxy-ready", params: {} };
    h.receive(ready);
    // An app shares the proxy's origin and can send this itself.
    h.receive(ready);
    expect(posted).toEqual([
      {
        jsonrpc: "2.0",
        method: "ui/notifications/sandbox-resource-ready",
        params: { html: "<p>planner</p>" },
      },
    ]);
  });

  it("answers initialize with the spec's version, what it offers and where the app is drawn", async () => {
    const { h, posted } = host();
    h.receive({
      jsonrpc: "2.0",
      id: 1,
      method: "ui/initialize",
      params: {
        appInfo: { name: "Desk planner", version: "1" },
        appCapabilities: {},
        protocolVersion: PROTOCOL_VERSION,
      },
    });
    await settle();
    expect(posted[0]).toEqual({
      jsonrpc: "2.0",
      id: 1,
      result: {
        protocolVersion: "2026-01-26",
        hostInfo: { name: "openarity", version: "1" },
        hostCapabilities: { openLinks: {}, serverTools: {}, message: { text: {} } },
        hostContext: context,
      },
    });
  });

  it("hands over the call's input and result once the app says it is initialized, and only once", () => {
    const { h, posted } = host();
    h.receive({ jsonrpc: "2.0", method: "ui/notifications/initialized" });
    // An app can send this again itself: its call is not handed over twice.
    h.receive({ jsonrpc: "2.0", method: "ui/notifications/initialized" });
    expect(posted).toEqual([
      {
        jsonrpc: "2.0",
        method: "ui/notifications/tool-input",
        params: { arguments: { floor: 3 } },
      },
      { jsonrpc: "2.0", method: "ui/notifications/tool-result", params: result },
    ]);
  });

  it("sends no result for a call that has none", () => {
    const { h, posted } = host({ toolInput: () => null, toolResult: () => null });
    h.receive({ jsonrpc: "2.0", method: "ui/notifications/initialized" });
    expect(posted).toEqual([
      { jsonrpc: "2.0", method: "ui/notifications/tool-input", params: { arguments: {} } },
    ]);
  });

  it("tells a started app what changed, and an app not yet started nothing", () => {
    const { h, posted } = host();
    h.contextChanged({ ...context, theme: "dark" });
    expect(posted).toEqual([]);
    h.receive({ jsonrpc: "2.0", method: "ui/notifications/initialized" });
    posted.length = 0;
    h.contextChanged({ ...context, displayMode: "fullscreen" });
    expect(posted).toEqual([
      {
        jsonrpc: "2.0",
        method: "ui/notifications/host-context-changed",
        params: { ...context, displayMode: "fullscreen" },
      },
    ]);
  });

  it("calls a tool through the dashboard and answers with the server's result", async () => {
    const callTool = vi.fn(async () => ({ content: [{ type: "text", text: "reserved" }] }));
    const { h, posted } = host({ callTool });
    h.receive({
      jsonrpc: "2.0",
      id: "a",
      method: "tools/call",
      params: { name: "reserve_desks", arguments: { desks: ["3A"] } },
    });
    await settle();
    expect(callTool).toHaveBeenCalledWith("reserve_desks", { desks: ["3A"] });
    expect(posted).toEqual([
      { jsonrpc: "2.0", id: "a", result: { content: [{ type: "text", text: "reserved" }] } },
    ]);
  });

  it("hands a handler that failed back as an error result, and nothing of the dashboard's own error", async () => {
    const { h, posted } = host({
      callTool: async () => {
        throw new Error("secret detail from inside the dashboard");
      },
    });
    h.receive({ jsonrpc: "2.0", id: 2, method: "tools/call", params: { name: "reserve_desks" } });
    await settle();
    expect(posted).toEqual([
      {
        jsonrpc: "2.0",
        id: 2,
        result: {
          content: [{ type: "text", text: "The dashboard could not do that." }],
          isError: true,
        },
      },
    ]);
  });

  it("refuses a malformed call without making it", async () => {
    const callTool = vi.fn();
    const { h, posted } = host({ callTool });
    for (const params of [
      {},
      { name: "" },
      { name: 3 },
      { name: "x", arguments: [] },
      { name: "x", arguments: "y" },
    ]) {
      h.receive({ jsonrpc: "2.0", id: 3, method: "tools/call", params });
    }
    await settle();
    expect(callTool).not.toHaveBeenCalled();
    expect(posted).toHaveLength(5);
    for (const p of posted) expect(p.error).toMatchObject({ code: -32602 });
  });

  it("sends the text of a message as the person's, and nothing that is not text", async () => {
    const message = vi.fn(async () => true);
    const { h, posted } = host({ message });
    h.receive({
      jsonrpc: "2.0",
      id: 4,
      method: "ui/message",
      params: {
        role: "user",
        content: [
          { type: "text", text: "Reserved 3A to 3F." },
          { type: "image", data: "AAAA", mimeType: "image/png" },
          { type: "text", text: "Thursday." },
        ],
      },
    });
    await settle();
    expect(message).toHaveBeenCalledWith("Reserved 3A to 3F.\n\nThursday.");
    expect(posted).toEqual([{ jsonrpc: "2.0", id: 4, result: {} }]);
  });

  it("sends no message that is empty, too long, not the person's or not sent", async () => {
    const message = vi.fn(async () => false);
    const { h, posted } = host({ message });
    const ask = (id: number, params: unknown) =>
      h.receive({ jsonrpc: "2.0", id, method: "ui/message", params });
    ask(5, { role: "user", content: [{ type: "image", data: "AAAA" }] });
    ask(6, { role: "user", content: [{ type: "text", text: "x".repeat(MAX_MESSAGE + 1) }] });
    ask(9, { role: "user", content: [{ type: "text", text: "  \n " }] });
    ask(7, { role: "assistant", content: [{ type: "text", text: "hi" }] });
    ask(8, { role: "user", content: [{ type: "text", text: "hi" }] });
    await settle();
    expect(message).toHaveBeenCalledTimes(1);
    expect(posted).toEqual([
      { jsonrpc: "2.0", id: 5, result: { isError: true } },
      { jsonrpc: "2.0", id: 6, result: { isError: true } },
      { jsonrpc: "2.0", id: 9, result: { isError: true } },
      {
        jsonrpc: "2.0",
        id: 7,
        error: { code: -32602, message: "ui/message takes the user role and content" },
      },
      { jsonrpc: "2.0", id: 8, result: { isError: true } },
    ]);
  });

  it("opens only a web link, and only through the dashboard", async () => {
    const openLink = vi.fn(async () => true);
    const { h, posted } = host({ openLink });
    const refused = [
      "javascript:alert(1)",
      "data:text/html,x",
      "file:///etc/passwd",
      "//example.com",
      "",
      "not a url",
    ];
    for (const url of [...refused, "https://example.com/a?b=1"]) {
      h.receive({ jsonrpc: "2.0", id: url, method: "ui/open-link", params: { url } });
    }
    await settle();
    expect(openLink).toHaveBeenCalledTimes(1);
    expect(openLink).toHaveBeenCalledWith("https://example.com/a?b=1");
    expect(posted.map((p) => p.result)).toEqual([...refused.map(() => ({ isError: true })), {}]);
  });

  it("takes a size, and nothing that is not one", () => {
    const resize = vi.fn();
    const { h } = host({ resize });
    for (const height of [-1, Number.NaN, "300", Number.POSITIVE_INFINITY, 412]) {
      h.receive({
        jsonrpc: "2.0",
        method: "ui/notifications/size-changed",
        params: { width: 600, height },
      });
    }
    expect(resize).toHaveBeenCalledTimes(1);
    expect(resize).toHaveBeenCalledWith(412);
  });

  it("goes inline when the app asks, and stays where the person put it otherwise", async () => {
    const inline = vi.fn();
    const { h, posted } = host({ inline });
    const ask = (id: number, mode: unknown) =>
      h.receive({ jsonrpc: "2.0", id, method: "ui/request-display-mode", params: { mode } });
    // Full screen is the person's alone: an app could draw its own consent over the page.
    ask(1, "fullscreen");
    ask(2, "pip");
    ask(3, 5);
    await settle();
    expect(inline).not.toHaveBeenCalled();
    h.contextChanged({ ...context, displayMode: "fullscreen" });
    ask(4, "fullscreen");
    ask(5, "inline");
    await settle();
    expect(inline).toHaveBeenCalledTimes(1);
    expect(posted.map((p) => p.result)).toEqual([
      { mode: "inline" },
      { mode: "inline" },
      { mode: "inline" },
      { mode: "fullscreen" },
      { mode: "inline" },
    ]);
  });

  it("refuses what it does not offer, and drops what is not JSON-RPC", async () => {
    const { h, posted } = host();
    h.receive({ jsonrpc: "2.0", id: 10, method: "resources/read", params: { uri: "ui://x" } });
    h.receive({ jsonrpc: "1.0", id: 11, method: "ping" });
    h.receive("ping");
    h.receive(null);
    h.receive({ jsonrpc: "2.0", id: { x: 1 }, method: "ping" });
    h.receive({ jsonrpc: "2.0", id: 12, result: {} });
    await settle();
    expect(posted).toEqual([
      {
        jsonrpc: "2.0",
        id: 10,
        error: { code: -32601, message: "resources/read is not offered by this host" },
      },
    ]);
  });

  it("asks the app to tear down, once", () => {
    const { h, posted } = host();
    h.teardown();
    h.teardown();
    expect(posted).toEqual([
      { jsonrpc: "2.0", id: "teardown-1", method: "ui/resource-teardown", params: {} },
    ]);
  });
});

describe("proxyURL", () => {
  it("names each kind of domain the page asked for as the proxy reads them", () => {
    expect(
      proxyURL("https://apps.example.com/", {
        connectDomains: ["https://api.example.com", "wss://live.example.com"],
        resourceDomains: ["https://cdn.example.com"],
        frameDomains: ["https://maps.example.com"],
        baseUriDomains: ["https://example.com"],
      }),
    ).toBe(
      "https://apps.example.com/proxy?connect=https%3A%2F%2Fapi.example.com&connect=wss%3A%2F%2Flive.example.com" +
        "&resource=https%3A%2F%2Fcdn.example.com&frame=https%3A%2F%2Fmaps.example.com&base=https%3A%2F%2Fexample.com",
    );
  });

  it("asks for nothing when the page asked for nothing", () => {
    expect(proxyURL("https://apps.example.com", null)).toBe("https://apps.example.com/proxy");
    expect(proxyURL("https://apps.example.com", {})).toBe("https://apps.example.com/proxy");
  });

  it("keeps as many as the brain does, and none it would not", () => {
    const many = Array.from({ length: MAX_DOMAINS + 5 }, (_, i) => `https://d${i}.example.com`);
    const u = new URL(
      proxyURL("https://apps.example.com", {
        connectDomains: ["", `https://${"a".repeat(300)}.com`, ...many],
      }),
    );
    expect(u.searchParams.getAll("connect")).toEqual(many.slice(0, MAX_DOMAINS));
  });
});

describe("the helpers", () => {
  it("reads a tool's words, and none from a call with none", () => {
    expect(wordsOf(result)).toBe("Nine desks are free.");
    expect(wordsOf(null)).toBe("");
    expect(wordsOf({ structuredContent: { a: 1 } })).toBe("");
  });

  it("joins only text", () => {
    expect(
      textOf([
        { type: "text", text: " a " },
        { type: "resource" },
        "b",
        { type: "text", text: "c" },
      ]),
    ).toBe("a \n\nc");
  });

  it("takes only web addresses", () => {
    expect(webURL("http://example.com")).toBe("http://example.com/");
    expect(webURL("mailto:a@example.com")).toBeNull();
    expect(webURL("//example.com")).toBeNull();
  });

  it("shows text with what would hide marked, and line breaks kept", () => {
    expect(shownText("Allow\u202Eexe.txt")).toBe("Allow\uFFFDexe.txt");
    expect(shownText("a\u0000b\u200Fc\u2066d")).toBe("a\uFFFDb\uFFFDc\uFFFDd");
    expect(shownText("line one\n\tline two")).toBe("line one\n\tline two");
    expect(shownText("crlf\r\n")).toBe("crlf\r\n");
  });

  it("marks what draws nothing, and keeps an emoji whole", () => {
    const M = "\uFFFD";
    for (const hidden of [
      "\u200B",
      "\u200C",
      "\u200D",
      "\u2060",
      "\u2064",
      "\uFEFF",
      "\u00AD",
      "\u2028",
      "\u2029",
      "\uFE0F",
      "\u{E0041}",
      "\u{E0100}",
    ]) {
      expect(shownText(`a${hidden}b`)).toBe(`a${M}b`);
    }
    // Joiners and selectors inside an emoji are the emoji's own.
    for (const emoji of ["❤\u{FE0F}", "👨\u{200D}👩\u{200D}👧", "🏳\u{FE0F}\u{200D}🌈", "👍🏽"])
      expect(shownText(emoji)).toBe(emoji);
    // Tags are marked even inside an emoji: they can carry words a model reads.
    expect(shownText("👍\u{E0068}\u{E0069}")).toBe(`👍${M}${M}`);
  });

  it("keeps only a well-formed emoji's own joiners and selectors", () => {
    const M = "\uFFFD";
    // A run after an emoji, or after a sign that is pictographic, is not the emoji's.
    expect(shownText("😀\u200D\uFE0F\uFE0E\u200D\u200D\uFE0F")).toBe(`😀${M.repeat(6)}`);
    expect(shownText("©\u200D\u200D")).toBe(`©${M}${M}`);
    expect(shownText("©\uFE0F")).toBe("©\uFE0F");
    // A keycap, and the three subdivision flags, are whole.
    for (const ok of [
      "1\uFE0F\u20E3",
      "#\uFE0F\u20E3",
      "🏴\u{E0067}\u{E0062}\u{E0065}\u{E006E}\u{E0067}\u{E007F}",
      "🏴\u{E0067}\u{E0062}\u{E0073}\u{E0063}\u{E0074}\u{E007F}",
      "🏴\u{E0067}\u{E0062}\u{E0077}\u{E006C}\u{E0073}\u{E007F}",
      "🇮🇳",
    ]) {
      expect(shownText(ok)).toBe(ok);
    }
    // Any other tag run on a black flag is words for a model, not a flag.
    expect(shownText("🏴\u{E0068}\u{E0069}\u{E007F}")).toBe(`🏴${M}${M}${M}`);
  });

  it("keeps a joiner that is part of a word in a script written joined", () => {
    for (const word of ["می\u200Cخواهم", "क्\u200Dष", "ক্\u200Cষ", "ಕ್\u200Dಷ"]) {
      expect(shownText(word)).toBe(word);
    }
    // Between Latin letters, or doubled, or at an edge, it is hidden: marked.
    expect(shownText("a\u200Cb")).toBe("a\uFFFDb");
    expect(shownText("می\u200C\u200Cخواهم")).toBe("می\uFFFD\uFFFDخواهم");
    expect(shownText("\u200Cمی")).toBe("\uFFFDمی");
  });

  it("marks what else draws nothing", () => {
    for (const ch of [
      "\u034F",
      "\u115F",
      "\u17B4",
      "\u180B",
      "\u2065",
      "\u206A",
      "\u3164",
      "\uFFA0",
    ]) {
      expect(shownText(`a${ch}b`)).toBe("a\uFFFDb");
    }
  });

  it("lists every domain once, as the proxy keeps them", () => {
    const many = Array.from({ length: MAX_DOMAINS + 3 }, (_, i) => `https://d${i}.example.com`);
    expect(domainsOf({ connectDomains: ["", `https://${"a".repeat(300)}.com`, ...many] })).toEqual(
      many.slice(0, MAX_DOMAINS),
    );
    expect(
      domainsOf({
        connectDomains: ["https://a.example.com"],
        resourceDomains: ["https://a.example.com", "https://b.example.com"],
      }),
    ).toEqual(["https://a.example.com", "https://b.example.com"]);
    expect(domainsOf(null)).toEqual([]);
  });
});

describe("shownText without Intl.Segmenter", () => {
  it("still loads, and marks every joiner and selector, an emoji's too", async () => {
    vi.resetModules();
    // A browser from before it.
    const intl = Intl as { Segmenter?: typeof Intl.Segmenter };
    const real = intl.Segmenter;
    intl.Segmenter = undefined;
    try {
      const fresh = await import("./shown-text");
      expect(fresh.shownText("❤\u{FE0F}")).toBe("❤\uFFFD");
      expect(fresh.shownText("a\u200Bb")).toBe("a\uFFFDb");
    } finally {
      intl.Segmenter = real;
    }
  });
});

describe("shownText's emoji", () => {
  const M = "\u{FFFD}";

  it("keeps no joiner between pictographs that do not draw as emoji", () => {
    expect(shownText("©\u{200D}©\u{200D}©")).toBe(`©${M}©${M}©`);
    expect(shownText("😀\u{FE0E}\u{200D}😀")).toBe(`😀${M}${M}😀`);
    // Without the `v` flag, the same from its parts.
    const fallback = fallbackEmoji();
    for (const ok of [
      "👨\u{200D}👩\u{200D}👧",
      "🏳\u{FE0F}\u{200D}🌈",
      "👍🏽",
      "1\u{FE0F}\u{20E3}",
      "🇮🇳",
    ]) {
      expect(fallback.test(ok)).toBe(true);
    }
    for (const no of ["©\u{200D}©", "😀\u{FE0E}\u{200D}😀", "😀\u{200D}\u{200D}😀"]) {
      expect(fallback.test(no)).toBe(false);
    }
  });

  it("marks what a language may use but a reader cannot see, on purpose", () => {
    // Pinned: a decision, not an accident. See shown-text.ts.
    expect(shownText("שלום\u{200F}!")).toBe(`שלום${M}!`);
    expect(shownText("co\u{00AD}operate")).toBe(`co${M}operate`);
    expect(shownText("葛\u{E0100}")).toBe(`葛${M}`);
    expect(shownText("می\u{200C} خواهم")).toBe(`می${M} خواهم`);
  });

  it("cuts a long text between whole characters, and counts the rest in characters", () => {
    const family = "👨\u{200D}👩\u{200D}👧";
    const cut = shownStart(`${"a".repeat(9)}${family}b`, 10);
    // The family is five characters: it does not fit, so it is not split.
    expect(cut.text).toBe("a".repeat(9));
    expect(cut.more).toBe(6);
    const whole = shownStart("😀".repeat(3), 3);
    expect(whole).toEqual({ text: "😀😀😀", more: 0 });
  });
});
