/**
 * A screen drawn over the whole window, and what that takes from the page
 * under it: Escape ends it, heard first, unless another layer is open over it
 * (a dialog, the palette, a menu), whose Escape it is; nothing behind it
 * scrolls; and when it ends, focus goes back to what opened it.
 */
import { type RefObject, useEffect, useRef } from "react";

export function useFullscreen({
  full,
  over,
  opener,
  onLeave,
}: {
  full: boolean;
  /** What is drawn over the window: a layer inside it is its own, not another. */
  over: RefObject<HTMLElement | null>;
  /** What opened it, to take focus back. */
  opener: RefObject<HTMLElement | null>;
  onLeave: () => void;
}) {
  // Read when Escape is pressed: a new one each render does not start it again.
  const leave = useRef(onLeave);
  leave.current = onLeave;
  useEffect(() => {
    if (!full) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented || layerOver(over.current)) return;
      leave.current();
    };
    document.addEventListener("keydown", onKey, { capture: true });
    const held = [
      document.body,
      ...document.querySelectorAll<HTMLElement>("main, [data-scroller]"),
    ];
    const before = held.map((el) => el.style.overflow);
    for (const el of held) el.style.overflow = "hidden";
    return () => {
      document.removeEventListener("keydown", onKey, { capture: true });
      held.forEach((el, i) => {
        el.style.overflow = before[i] ?? "";
      });
      opener.current?.focus();
    };
  }, [full, over, opener]);
}

/**
 * Whether another layer the person opened (a dialog, a menu, a popover) is
 * over the page, outside this screen. A tooltip is not one: it is a hint
 * that came with the pointer, and Escape is for the screen under it.
 */
export function layerOver(screen: HTMLElement | null): boolean {
  return [
    ...document.querySelectorAll(
      '[role="dialog"], [role="alertdialog"], [role="menu"], [data-radix-popper-content-wrapper]',
    ),
  ].some((el) => !screen?.contains(el) && el.querySelector('[role="tooltip"]') === null);
}
