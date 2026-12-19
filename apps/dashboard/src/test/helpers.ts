/** Small helpers the page tests share. */

import { type AnyRoute, createRoute } from "@tanstack/react-router";
import { screen } from "@testing-library/react";
import axe from "axe-core";
import { onTestFinished, vi } from "vitest";

/**
 * The radios and pickers scroll their active option into view, which jsdom
 * lacks. Whatever was there before comes back when the test ends, the
 * setup's own stub included; the returned function brings it back sooner.
 */
export function stubScroll(): () => void {
  const before = Object.getOwnPropertyDescriptor(Element.prototype, "scrollIntoView");
  Element.prototype.scrollIntoView = vi.fn();
  const restore = () => {
    if (before) Object.defineProperty(Element.prototype, "scrollIntoView", before);
    else delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
  };
  onTestFinished(restore);
  return restore;
}

/** A page at path whose loader never ends: a navigation to it is held, for what shows meanwhile. */
export function heldRoute(path: string): AnyRoute {
  return createRoute({
    // showAt hangs it off its own root.
    getParentRoute: () => undefined as unknown as AnyRoute,
    path,
    loader: () => new Promise<never>(() => {}),
    component: () => null,
  }) as unknown as AnyRoute;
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

/**
 * The lines saying a read failed beside what is still shown, as their text:
 * each is a polite status. hidden counts those behind an open sheet too.
 */
export function failedLines(hidden = false): string[] {
  return screen
    .queryAllByRole("status", { hidden })
    .map((s) => s.textContent ?? "")
    .filter((t) => t.startsWith("Couldn't"));
}
