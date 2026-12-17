/**
 * Text from a tool's own screen (an MCP App), as the person is shown it and
 * as it is sent: every character that draws nothing, turns the direction of
 * text, or controls it is shown as a mark, so nothing reads as what it is not
 * and nothing hidden reaches a model.
 *
 * Kept as written: tab and line endings; a whole emoji (Unicode's recommended
 * set, so its joiners, selectors, skin tones, keycaps and flags); and one
 * joiner between two letters of a script written joined (Arabic, Persian,
 * the Indic scripts and their kin), where it is part of the word.
 *
 * Marked even where a language uses them, on purpose: left-to-right and
 * right-to-left marks, the soft hyphen, ideographic variation selectors.
 * Each can carry what a reader does not see; the person reads the mark, and
 * the agent gets what they read.
 */

/** The mark shown, and sent, in place of what would hide. */
export const MARK = "\u{FFFD}";

/** Anything that would hide, tab and line endings aside: if none, the text is shown as it is. */
const ANY_HIDDEN = /(?![\t\n\r])[\p{Default_Ignorable_Code_Point}\p{Cf}\p{Cc}\p{Zl}\p{Zp}]/u;
const HIDDEN = /^(?![\t\n\r])[\p{Default_Ignorable_Code_Point}\p{Cf}\p{Cc}\p{Zl}\p{Zp}]$/u;

export function shownText(v: string): string {
  if (!ANY_HIDDEN.test(v)) return v;
  const cs = [...v];
  const emoji = inEmoji(v, cs.length);
  let out = "";
  for (let i = 0; i < cs.length; i++) {
    const ch = cs[i] as string;
    out += HIDDEN.test(ch) && !emoji[i] && !joinsLetters(cs, i) ? MARK : ch;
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
  // Enough of the start to hold `most` characters, however wide.
  const head = v.slice(0, most * 2);
  let taken = 0;
  let end = 0;
  for (const g of graphemesOf(head)) {
    const n = [...g].length;
    if (taken + n > most) break;
    taken += n;
    end += g.length;
  }
  return { text: shownText(v.slice(0, end)), more: total - taken };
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

/** The patterns a whole emoji is built from, for a browser without Unicode's own list. */
const FLAG = String.raw`\p{Regional_Indicator}{2}`;
const KEYCAP = String.raw`[#*0-9]\u{FE0F}?\u{20E3}`;
/** England, Scotland and Wales: the only subdivision flags in the recommended set. */
const SUBDIVISION = String.raw`\u{1F3F4}\u{E0067}\u{E0062}(?:\u{E0065}\u{E006E}\u{E0067}|\u{E0073}\u{E0063}\u{E0074}|\u{E0077}\u{E006C}\u{E0073})\u{E007F}`;
/** A pictograph drawn as an emoji: by default, or asked to be; with a skin tone if it has one. */
const DRAWN = String.raw`(?:\p{Emoji_Presentation}|\p{Extended_Pictographic}\u{FE0F})\p{Emoji_Modifier}?`;
/** Pictographs drawn as emoji, joined: the longest in the recommended set joins seven. */
const JOINED_EMOJI = String.raw`${DRAWN}(?:\u{200D}${DRAWN}){0,6}`;
/** One pictograph asked to be drawn as text or as an emoji. */
const SELECTED = String.raw`\p{Extended_Pictographic}[\u{FE0E}\u{FE0F}]`;

let emoji: RegExp | undefined;
const V_FLAG: string = "v";

/**
 * A whole emoji: Unicode's recommended set where the browser knows it (the
 * `v` flag), otherwise the same built from its parts. Joiners between
 * pictographs that do not draw as emoji, such as `©`, are not one.
 */
function emojiPattern(): RegExp {
  if (emoji) return emoji;
  try {
    // Made at run time, not written as a literal: a browser without the `v`
    // flag would fail to read this whole file, rather than only this line.
    emoji = new RegExp(String.raw`^\p{RGI_Emoji}$`, V_FLAG);
  } catch {
    emoji = fallbackEmoji();
  }
  return emoji;
}

/** The pattern used where a browser has no `v` flag; exported for its tests. */
export function fallbackEmoji(): RegExp {
  return new RegExp(`^(?:${FLAG}|${KEYCAP}|${SUBDIVISION}|${JOINED_EMOJI}|${SELECTED})$`, "u");
}

/** A letter or mark of a script written joined, where a joiner or non-joiner is part of the word. */
const JOINED =
  /^(?=[\p{L}\p{M}])[\p{scx=Arabic}\p{scx=Syriac}\p{scx=Nko}\p{scx=Mongolian}\p{scx=Devanagari}\p{scx=Bengali}\p{scx=Gurmukhi}\p{scx=Gujarati}\p{scx=Oriya}\p{scx=Tamil}\p{scx=Telugu}\p{scx=Kannada}\p{scx=Malayalam}\p{scx=Sinhala}\p{scx=Khmer}\p{scx=Myanmar}]$/u;

/** A single zero width joiner or non-joiner between two letters of a script written joined. */
function joinsLetters(cs: string[], i: number): boolean {
  const ch = cs[i];
  if (ch !== "\u{200C}" && ch !== "\u{200D}") return false;
  return JOINED.test(cs[i - 1] ?? "") && JOINED.test(cs[i + 1] ?? "");
}
