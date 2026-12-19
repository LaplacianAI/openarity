/** Small helpers the page tests share. */
import axe from "axe-core";
import { onTestFinished, vi } from "vitest";

/** The radios and pickers scroll their active option into view, which jsdom lacks. */
export function stubScroll() {
  Element.prototype.scrollIntoView = vi.fn();
  onTestFinished(() => {
    delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
  });
}

/**
 * The body of the first request with this method the brain was sent, parsed;
 * undefined if none. T names what the test expects it to hold.
 */
export function sent<T = Record<string, unknown>>(
  seen: { method: string; body: BodyInit | null | undefined }[],
  method: string,
): T | undefined {
  const s = seen.find((x) => x.method === method);
  return s ? (JSON.parse(String(s.body)) as T) : undefined;
}

/**
 * What axe finds wrong with what is on the page, each as its rule and the
 * elements it is about: none is the answer wanted. Contrast is left to the
 * browser checks, as jsdom draws no colour; and landmarks to the shell, as a
 * page test draws the page alone, outside the shell's main.
 */
export async function axeProblems(within: Element = document.body): Promise<string[]> {
  const found = await axe.run(within, {
    rules: { "color-contrast": { enabled: false }, region: { enabled: false } },
  });
  return found.violations.map(
    (v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`,
  );
}
