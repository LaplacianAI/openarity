/**
 * Where focus goes when the control holding it goes, or comes back. A
 * retry's line and a Load more button both leave, or are greyed, while what
 * they asked for is read; focus on them would fall to the page, and a
 * keyboard or screen-reader user would start over from the top. Focus that
 * fell is put back: on the control again if it is still there, or on the
 * nearest named part of the page that is.
 */
import { useEffect, useRef, useState } from "react";

/**
 * Marks where focus landed that is not a control. styles.css names it to
 * draw no ring for a pointer, and keeps the ring for a keyboard; its test
 * checks the stylesheet still does.
 */
export const LANDING = "data-focus-landing";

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
 * Puts focus on `el` without scrolling it to its top. A control takes it as
 * it is. Anything else takes focus only while it holds it, marked LANDING
 * (where reading goes on, not something to press); if it can't take focus
 * (hidden, gone), it is left as it was. Leaving the window blurs it too, but
 * it still holds the page's focus, and has it on coming back: it stays marked.
 */
export function moveFocusTo(el: HTMLElement) {
  if (el.tabIndex >= 0 || el.hasAttribute("tabindex")) {
    el.focus({ preventScroll: true });
    return;
  }
  el.setAttribute("tabindex", "-1");
  el.setAttribute(LANDING, "");
  const unmark = () => {
    if (document.activeElement === el) return;
    el.removeEventListener("blur", unmark);
    el.removeAttribute("tabindex");
    el.removeAttribute(LANDING);
  };
  el.addEventListener("blur", unmark);
  el.focus({ preventScroll: true });
  unmark();
}

/**
 * Calls `then` once the person presses, or focuses, anything outside `own`:
 * whatever focus does next is theirs. Returns the way to stop watching.
 */
export function watchElsewhere(own: () => Element | null, then: () => void): () => void {
  const outside = (e: Event) => {
    if (!(e.target instanceof Node && own()?.contains(e.target))) then();
  };
  document.addEventListener("pointerdown", outside, true);
  document.addEventListener("focusin", outside, true);
  return () => {
    document.removeEventListener("pointerdown", outside, true);
    document.removeEventListener("focusin", outside, true);
  };
}

/** What a rescue was armed with: the control that had focus, and where it stood. */
export type Armed = { control: HTMLElement; around: Element[] };

/**
 * Focus kept for a control that goes, or is greyed, while what it asked for
 * is read. `arm()` when it is used, `settle(to)` when the read ends: if
 * focus fell meanwhile, it goes where `to` says. Armed only when focus is
 * in `own` then (Safari doesn't focus a button it clicks, and focus that
 * was never there is not owed back); disarmed once the person presses or
 * focuses elsewhere, as what they do next is theirs. `gone` is where focus
 * goes if `own` itself is removed while armed (taken once, when the hook
 * starts: callers pass a function of what was armed); by default nowhere.
 */
export function useFocusRescue<E extends HTMLElement>(gone?: (armed: Armed) => HTMLElement | null) {
  const own = useRef<E>(null);
  const armed = useRef<(Armed & { stop: () => void }) | null>(null);
  // Made once and kept: its parts touch only refs, and effects name them.
  const [rescue] = useState(() => {
    const disarm = () => {
      armed.current?.stop();
      armed.current = null;
    };
    return {
      own,
      /** The control was used: if it holds focus, that focus is kept for it. */
      arm: () => {
        disarm();
        const control = document.activeElement;
        if (!(control instanceof HTMLElement) || !own.current?.contains(control)) return;
        armed.current = {
          control,
          around: ancestorsOf(own.current),
          stop: watchElsewhere(() => own.current, disarm),
        };
      },
      /** The read ended: focus that fell goes where `to` says. */
      settle: (to: (armed: Armed) => HTMLElement | null) => {
        const was = armed.current;
        if (!was) return;
        disarm();
        if (!focusFell()) return;
        const target = to(was);
        if (target?.isConnected) moveFocusTo(target);
      },
      disarm,
      /** `own` went while armed: focus that fell goes where `gone` says. */
      gone: () => {
        const was = armed.current;
        disarm();
        if (!was || !gone || !focusFell()) return;
        const target = gone(was);
        if (target?.isConnected) moveFocusTo(target);
      },
    };
  });
  useEffect(() => rescue.gone, [rescue]);
  return rescue;
}
