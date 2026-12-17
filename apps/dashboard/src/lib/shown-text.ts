/**
 * Text from a tool's own screen (an MCP App), as the person is shown it and
 * as it is sent: every character that draws nothing, turns the direction of
 * text, or controls it is shown as a mark, so nothing reads as what it is not
 * and nothing hidden reaches a model.
 *
 * Kept as written: tab and line endings; a whole emoji (Unicode's recommended
 * set, so its joiners, selectors, skin tones, keycaps and flags); and one
 * joiner between two letters of a script written joined (Arabic, Persian,
 * the Indic scripts and their kin), where it is part of the word. A browser
 * without Unicode's set (no regex `v` flag) keeps fewer: a joined emoji there
 * shows its joiners marked, rather than let one through that carries words.
 *
 * Marked even where a language uses them, on purpose: left-to-right and
 * right-to-left marks, the soft hyphen, ideographic variation selectors.
 * Each can carry what a reader does not see; the person reads the mark, and
 * the agent gets what they read.
 */

import { SHOWN_NAME } from "@/lib/app-limits";

/** The mark shown, and sent, in place of what would hide. */
export const MARK = "\u{FFFD}";

/** A character that would hide: tab and line endings aside. */
const HIDDEN_CHAR = String.raw`(?![\t\n\r])[\p{Default_Ignorable_Code_Point}\p{Cf}\p{Cc}\p{Zl}\p{Zp}]`;
/** Anywhere in a text: if none, the text is shown as it is. */
const ANY_HIDDEN = new RegExp(HIDDEN_CHAR, "u");
const HIDDEN = new RegExp(`^${HIDDEN_CHAR}$`, "u");

export function shownText(v: string): string {
  if (!ANY_HIDDEN.test(v)) return v;
  const cs = [...v];
  const kept = inEmoji(v, cs.length);
  let out = "";
  for (let i = 0; i < cs.length; i++) {
    const ch = cs[i] as string;
    out += HIDDEN.test(ch) && !kept[i] && !joinsLetters(cs, i) ? MARK : ch;
  }
  return out;
}

/**
 * The first `most` characters of a text, cut between whole characters (an
 * emoji is not split), then marked; and how many characters are left.
 */
export function shownStart(v: string, most: number): { text: string; more: number } {
  let total = 0;
  for (let i = 0; i < v.length; i++) {
    const c = v.charCodeAt(i);
    // A low surrogate is the second half of a character already counted.
    if (c < 0xdc00 || c > 0xdfff) total++;
  }
  if (total <= most) return { text: shownText(v), more: 0 };
  // Enough of the start to hold `most` characters, however wide. Its last
  // grapheme may run on past it, cut short: it is left out, so no emoji or
  // flag is split.
  const head = v.slice(0, most * 2);
  const graphemes = graphemesOf(head);
  if (head.length < v.length) graphemes.pop();
  let taken = 0;
  let end = 0;
  for (const g of graphemes) {
    const n = [...g].length;
    if (taken + n > most) break;
    taken += n;
    end += g.length;
  }
  return { text: shownText(v.slice(0, end)), more: total - taken };
}

/** A name, such as a tool's, shown in a line of its own words: marked, and cut short past `most` characters. */
export function shownName(v: string, most = SHOWN_NAME): string {
  const { text, more } = shownStart(v, most);
  return more > 0 ? `${text}…` : text;
}

/** Made when first needed: a browser without Intl.Segmenter still loads the page. */
let segmenter: Intl.Segmenter | null | undefined;

function graphemesOf(v: string): string[] {
  if (segmenter === undefined) {
    segmenter =
      typeof Intl.Segmenter === "function"
        ? new Intl.Segmenter(undefined, { granularity: "grapheme" })
        : null;
  }
  // Without one, characters: an emoji's joiners are then never its own.
  return segmenter ? Array.from(segmenter.segment(v), (s) => s.segment) : [...v];
}

/** Which characters are inside a whole emoji. */
function inEmoji(v: string, n: number): boolean[] {
  const kept = new Array<boolean>(n).fill(false);
  if (!PICTOGRAPHIC.test(v)) return kept;
  const whole = emojiPattern();
  let at = 0;
  for (const g of graphemesOf(v)) {
    const len = [...g].length;
    if (len > 1 && whole.test(g)) kept.fill(true, at, at + len);
    at += len;
  }
  return kept;
}

const PICTOGRAPHIC = /\p{Extended_Pictographic}|\p{Regional_Indicator}|\u{20E3}/u;

/**
 * Where a browser has no `v` flag, only the emoji whose hidden parts can be
 * told apart from their look without Unicode's own list. It fails closed:
 * joined emoji (a family, a flag with a rainbow, a skin tone joined to a
 * gender) are drawn there with their joiners marked, as no joiner can be told
 * from one that carries something.
 */
const KEYCAP = String.raw`[#*0-9]\u{FE0F}\u{20E3}`;
/** England, Scotland and Wales: the only subdivision flags in the recommended set. */
const SUBDIVISION = String.raw`\u{1F3F4}\u{E0067}\u{E0062}(?:\u{E0065}\u{E006E}\u{E0067}|\u{E0073}\u{E0063}\u{E0074}|\u{E0077}\u{E006C}\u{E0073})\u{E007F}`;
/** An emoji drawn as text by default, asked to be drawn as an emoji: the selector changes its look. */
const AS_EMOJI = String.raw`(?![#*0-9])(?!\p{Emoji_Presentation})\p{Emoji}\u{FE0F}`;

let wholeEmoji: RegExp | undefined;
const V_FLAG: string = "v";

/**
 * A whole emoji: Unicode's recommended set where the browser knows it (the
 * `v` flag), otherwise the few kinds above. Joiners between pictographs that
 * do not draw as emoji, such as `©`, are not one.
 */
function emojiPattern(): RegExp {
  if (wholeEmoji) return wholeEmoji;
  try {
    // Made at run time, not written as a literal: a browser without the `v`
    // flag would fail to read this whole file, rather than only this line.
    wholeEmoji = new RegExp(String.raw`^\p{RGI_Emoji}$`, V_FLAG);
  } catch {
    wholeEmoji = fallbackEmoji();
  }
  return wholeEmoji;
}

/** The pattern used where a browser has no `v` flag; exported for its tests. */
export function fallbackEmoji(): RegExp {
  return new RegExp(`^(?:${KEYCAP}|${SUBDIVISION}|${AS_EMOJI})$`, "u");
}

/** Scripts written joined, where a joiner or non-joiner is part of a word. */
const JOINED_SCRIPTS = [
  "Arabic",
  "Syriac",
  "Nko",
  "Mongolian",
  "Devanagari",
  "Bengali",
  "Gurmukhi",
  "Gujarati",
  "Oriya",
  "Tamil",
  "Telugu",
  "Kannada",
  "Malayalam",
  "Sinhala",
  "Khmer",
  "Myanmar",
];

/** A letter or mark of a script written joined, where a joiner or non-joiner is part of the word. */
const JOINED = new RegExp(
  `^(?=[\\p{L}\\p{M}])[${JOINED_SCRIPTS.map((x) => `\\p{scx=${x}}`).join("")}]$`,
  "u",
);

/** A single zero width joiner or non-joiner between two letters of a script written joined. */
function joinsLetters(cs: string[], i: number): boolean {
  const ch = cs[i];
  if (ch !== "\u{200C}" && ch !== "\u{200D}") return false;
  return JOINED.test(cs[i - 1] ?? "") && JOINED.test(cs[i + 1] ?? "");
}
