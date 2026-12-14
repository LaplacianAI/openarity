/**
 * Measures an element now and again whenever it, or its first child, changes
 * size, or `again` changes. jsdom lays nothing out and has no
 * ResizeObserver: there it is measured once each time.
 */
import { type RefObject, useLayoutEffect, useRef } from "react";

export function useResized(
  ref: RefObject<HTMLElement | null>,
  measure: (el: HTMLElement) => void,
  again?: unknown,
) {
  // The newest measure, without watching again each time the caller draws;
  // kept after render, not during it.
  const latest = useRef(measure);
  useLayoutEffect(() => {
    latest.current = measure;
  });
  // biome-ignore lint/correctness/useExhaustiveDependencies: again is what the caller measures anew on, read through the element
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const run = () => latest.current(el);
    run();
    if (typeof ResizeObserver === "undefined") return;
    const watch = new ResizeObserver(run);
    watch.observe(el);
    if (el.firstElementChild) watch.observe(el.firstElementChild);
    return () => watch.disconnect();
  }, [ref, again]);
}
