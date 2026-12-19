/**
 * Where focus goes when the control holding it goes. A retry's line and a
 * Load more button both leave once what they asked for works; focus on them
 * would fall to the page, and a keyboard or screen-reader user would start
 * over from the top. Both put it on what is still there instead.
 */

/**
 * The parts of a page worth landing on: each has a name a screen reader
 * says on arrival. A section or region counts only when it is named; a tab
 * panel and a dialog are named by their tab and title; main is the page's.
 */
const NAMED = [
  "section[aria-label]",
  "section[aria-labelledby]",
  "[role=region][aria-label]",
  "[role=region][aria-labelledby]",
  "[role=tabpanel]",
  "[role=dialog]",
  "main",
].join(", ");

/**
 * The nearest named part still on the page, from a control's ancestors as
 * they were when it was used, nearest first; null when none stands. Chosen
 * only once the page has drawn what it read: a part it sat in may be gone.
 */
export function landingFor(ancestors: readonly Element[]): HTMLElement | null {
  for (const n of ancestors) {
    if (n.isConnected && n instanceof HTMLElement && n.matches(NAMED)) return n;
  }
  return null;
}

/** An element's ancestors, nearest first. */
export function ancestorsOf(el: Element | null): Element[] {
  const out: Element[] = [];
  for (let n = el?.parentElement; n; n = n.parentElement) out.push(n);
  return out;
}

/** Whether focus has fallen to the page: nothing, or the body, holds it. */
export function focusFell(): boolean {
  return document.activeElement === null || document.activeElement === document.body;
}

/**
 * Moves focus to a part of the page that is not a control, without
 * scrolling it to its top. It takes focus only for as long as it holds it,
 * and draws no ring: it is where reading goes on, not something to press.
 */
export function land(el: HTMLElement) {
  if (!el.hasAttribute("tabindex")) {
    el.setAttribute("tabindex", "-1");
    el.addEventListener("blur", () => el.removeAttribute("tabindex"), { once: true });
  }
  el.setAttribute("data-focus-landing", "");
  el.addEventListener("blur", () => el.removeAttribute("data-focus-landing"), { once: true });
  el.focus({ preventScroll: true });
}

/**
 * Calls off when the person acts somewhere other than inside `own` (a press
 * or a focus elsewhere): whatever focus does next is theirs. Returns the way
 * to stop watching.
 */
export function onElsewhere(own: () => Element | null, off: () => void): () => void {
  const pressed = (e: Event) => {
    if (!own()?.contains(e.target as Node)) off();
  };
  const focused = (e: FocusEvent) => {
    if (e.target instanceof Node && !own()?.contains(e.target)) off();
  };
  document.addEventListener("pointerdown", pressed, true);
  document.addEventListener("focusin", focused, true);
  return () => {
    document.removeEventListener("pointerdown", pressed, true);
    document.removeEventListener("focusin", focused, true);
  };
}
