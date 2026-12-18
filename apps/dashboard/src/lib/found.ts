import { useMemo } from "react";

/** The mark's animation: `@keyframes call-found` in styles.css, held to it by found.test.ts. */
export const FOUND_ANIMATION = "call-found";

/**
 * What a link pointed at, found: scrolled into view and marked for a moment
 * so the eye finds it. A call (a line) goes to the middle; a screen, which
 * grows after it is found, goes to its head (`block: "start"`, under the
 * phone's header by its `scroll-mt`), so its top is what is seen. The mark goes when
 * its own animation ends (not one of what it holds, nor another of its own),
 * so a view drawn again later does not flash it a second time. With `focus`,
 * the keyboard and a screen reader start there too, unless focus is already
 * somewhere: a reader typing, or a field the page focused, keeps it.
 */
export function markFound(
  el: HTMLElement,
  {
    smooth = false,
    focus = false,
    block = "center",
  }: { smooth?: boolean; focus?: boolean; block?: "center" | "start" } = {},
) {
  el.scrollIntoView({ block, behavior: smooth ? "smooth" : "instant" });
  const at = document.activeElement;
  if (focus && (at === null || at === document.body)) {
    if (!el.hasAttribute("tabindex")) el.tabIndex = -1;
    el.focus({ preventScroll: true });
  }
  el.setAttribute("data-found", "");
  const done = (e: AnimationEvent) => {
    if (e.target !== el || e.animationName !== FOUND_ANIMATION) return;
    el.removeAttribute("data-found");
    el.removeEventListener("animationend", done);
  };
  el.addEventListener("animationend", done);
}

/**
 * The screen a link names, to be found once in the page's life: `held` is
 * kept by the page, which outlives the view (drawn again when the tab or the
 * layout changes), so a view drawn again does not scroll or flash again.
 * `attach` is the ref its item takes; made once per screen by `useFoundApp`.
 */
export type FoundApp = {
  ref: string;
  attach: (el: HTMLElement | null) => void;
};

/**
 * The screen a link names, as the conversation's items take it: found once
 * for `held`, then the conversation stops following its end (`onFound`), so
 * what arrives later leaves the reader there. Focus goes to it too, so the
 * keyboard and a screen reader start where the link pointed.
 */
export function useFoundApp(
  ref: string | undefined,
  held: { ref: string | null } | undefined,
  onFound: () => void,
): FoundApp | undefined {
  return useMemo(() => {
    if (!ref || !held) return undefined;
    return {
      ref,
      attach: (el: HTMLElement | null) => {
        if (!el || held.ref === ref) return;
        held.ref = ref;
        onFound();
        markFound(el, { focus: true, block: "start" });
      },
    };
  }, [ref, held, onFound]);
}
