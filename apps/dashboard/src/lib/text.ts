/**
 * Text as the brain measures it: a name in characters (code points), a
 * search in bytes of UTF-8.
 */

/** The brain's limit on a team's, channel's, bot's or agent's name, in characters (code points, as it counts them). */
export const MAX_NAME_CHARS = 200;
export const NAME_RULE = `A name is at most ${MAX_NAME_CHARS} characters, with no control characters (such as a tab) or line breaks.`;

/**
 * Whether a trimmed name is not one the brain takes: longer than it counts,
 * in code points rather than UTF-16 units, or holding a control character or
 * a line or paragraph separator. The brain's names.Fits.
 */
export function notAName(name: string): boolean {
  return [...name].length > MAX_NAME_CHARS || /[\p{Cc}\p{Zl}\p{Zp}]/u.test(name);
}

/** The longest search (`q`) the brain takes on any list, in bytes of UTF-8. */
export const MAX_QUERY_BYTES = 200;

/**
 * text cut to at most max bytes of UTF-8, never inside a character: what a
 * box keeps of what is typed or pasted, so the brain never refuses it.
 */
export function clampBytes(text: string, max: number): string {
  const encoder = new TextEncoder();
  if (encoder.encode(text).length <= max) return text;
  let out = "";
  let used = 0;
  for (const ch of text) {
    const n = encoder.encode(ch).length;
    if (used + n > max) break;
    out += ch;
    used += n;
  }
  return out;
}

/** The brain's reason as a sentence: it writes them in lower case, with no stop. */
export function sentence(s: string): string {
  const said = s.trim();
  return said.charAt(0).toUpperCase() + said.slice(1) + (/[.!?]$/.test(said) ? "" : ".");
}
