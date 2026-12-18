/**
 * What a link pointed at, found: scrolled into the middle of the view and
 * marked for a moment so the eye finds it. The mark goes when its animation
 * ends, so a view drawn again later does not flash it a second time.
 */
export function markFound(el: HTMLElement, { smooth = false }: { smooth?: boolean } = {}) {
  el.scrollIntoView({ block: "center", behavior: smooth ? "smooth" : "instant" });
  el.setAttribute("data-found", "");
  el.addEventListener("animationend", () => el.removeAttribute("data-found"), { once: true });
}
