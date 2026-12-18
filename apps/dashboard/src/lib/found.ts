/**
 * What a link pointed at, found: scrolled into the middle of the view and
 * marked for a moment so the eye finds it. The mark goes when its own
 * animation ends (not one of what it holds, nor another of its own), so a
 * view drawn again later does not flash it a second time. With `focus`, the
 * keyboard and a screen reader start there too.
 */
export function markFound(
  el: HTMLElement,
  { smooth = false, focus = false }: { smooth?: boolean; focus?: boolean } = {},
) {
  el.scrollIntoView({ block: "center", behavior: smooth ? "smooth" : "instant" });
  if (focus) {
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

/** The mark's animation, in styles.css. */
export const FOUND_ANIMATION = "call-found";
