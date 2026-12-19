/** Text as the brain measures it: in bytes of UTF-8, where it counts bytes. */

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
