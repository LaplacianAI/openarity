/** Small helpers the page tests share. */
import { onTestFinished, vi } from "vitest";

/** The radios and pickers scroll their active option into view, which jsdom lacks. */
export function stubScroll() {
  Element.prototype.scrollIntoView = vi.fn();
  onTestFinished(() => {
    delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
  });
}

/** The body of the first request with this method the brain was sent, parsed; undefined if none. */
export function sent(
  seen: { method: string; body: BodyInit | null | undefined }[],
  method: string,
) {
  const s = seen.find((x) => x.method === method);
  return s ? JSON.parse(String(s.body)) : undefined;
}
