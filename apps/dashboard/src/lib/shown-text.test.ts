/**
 * What a person is shown of an app's text, and what is sent: what would hide
 * is marked, a whole emoji and a joined word keep their own joiners.
 */
import { describe, expect, it, vi } from "vitest";

import { fallbackEmoji, shownStart, shownText } from "./shown-text";

describe("shownText", () => {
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

  it("never cuts inside an emoji or a flag at the edge of what is shown", () => {
    const england = "🏴\u{E0067}\u{E0062}\u{E0065}\u{E006E}\u{E0067}\u{E007F}";
    // The flag starts inside the first `most` characters and runs past them.
    expect(shownStart(`😀😀${england}abc`, 4)).toEqual({ text: "😀😀", more: 10 });
    const family = "👨\u{200D}👩\u{200D}👧";
    // The head ends inside the family: none of it is shown.
    const long = shownStart(`${"😀".repeat(9999)}${family}`, 10_000);
    expect(long.text).toBe("😀".repeat(9999));
    expect(long.more).toBe(5);
  });
});

describe("shownText where a browser has no `v` flag", () => {
  const M = "\u{FFFD}";
  // Through a variable: written as a literal, the `v` flag is past the build's target.
  const V: string = "v";
  const RGI = new RegExp(String.raw`^\p{RGI_Emoji}$`, V);

  it("keeps nothing Unicode's own list would not", () => {
    const fallback = fallbackEmoji();
    const emoji = /\p{Emoji}/u;
    let checked = 0;
    for (let c = 0; c < 0x20000; c++) {
      const ch = String.fromCodePoint(c);
      if (!emoji.test(ch)) continue;
      for (const g of [
        `${ch}\u{FE0F}`,
        `${ch}\u{FE0E}`,
        `${ch}\u{200D}${ch}`,
        `${ch}\u{FE0F}\u{20E3}`,
        `${ch}\u{20E3}`,
      ]) {
        checked++;
        if (fallback.test(g))
          expect(RGI.test(g), [...g].map((x) => x.codePointAt(0)?.toString(16)).join(" ")).toBe(
            true,
          );
        // An emoji asked to be drawn as one is kept the same either way.
        if (g.endsWith("\u{FE0F}") && RGI.test(g)) expect(fallback.test(g)).toBe(true);
      }
    }
    expect(checked).toBeGreaterThan(5000);
  });

  it("marks a joined emoji's joiners, and what the `v` flag marks", async () => {
    vi.resetModules();
    // A browser from before the `v` flag: its RegExp refuses it.
    const Real = RegExp;
    vi.stubGlobal(
      "RegExp",
      new Proxy(Real, {
        construct(target, args: [string, string?]) {
          if (args[1]?.includes("v")) throw new SyntaxError("Invalid flags");
          return Reflect.construct(target, args);
        },
      }),
    );
    try {
      const old = await import("./shown-text");
      for (const kept of [
        "❤\u{FE0F}",
        "©\u{FE0F}",
        "1\u{FE0F}\u{20E3}",
        "🏴\u{E0067}\u{E0062}\u{E0073}\u{E0063}\u{E0074}\u{E007F}",
        "🇮🇳",
        "👍🏽",
      ]) {
        expect(old.shownText(kept)).toBe(kept);
      }
      // What could carry a bit unseen is marked, as with the `v` flag.
      expect(old.shownText("😀\u{200D}😀")).toBe(`😀${M}😀`);
      expect(old.shownText("😀\u{FE0F}")).toBe(`😀${M}`);
      expect(old.shownText("©\u{200D}©")).toBe(`©${M}©`);
      // Failing closed: a family is drawn with its joiners marked.
      expect(old.shownText("👨\u{200D}👩\u{200D}👧")).toBe(`👨${M}👩${M}👧`);
    } finally {
      vi.unstubAllGlobals();
      vi.resetModules();
    }
  });
});
