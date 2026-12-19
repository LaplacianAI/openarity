import { useEffect, useRef } from "react";

import { ancestorsOf, focusFell, land, landingFor, onElsewhere } from "@/lib/focus";

/**
 * Focus for a retry whose control goes once the retry works: the line or
 * error holding it is replaced by what was read. When it goes after a retry
 * from it, focus lands on the nearest named part of the page still standing
 * around where it was (lib/focus.ts), chosen once the page has drawn what it
 * read. Nothing moves when the retry fails again or throws, or when the
 * person pressed or focused something else meanwhile.
 *
 *   const { at, again } = useFocusAfterRetry<HTMLDivElement>();
 *   <div ref={at}>… <Button onClick={() => void again(query.refetch)} /></div>
 */
export function useFocusAfterRetry<E extends HTMLElement>() {
  const at = useRef<E>(null);
  // While a retry from here may yet work: where it was, and the watch on the person.
  const asked = useRef<{ around: Element[]; stop: () => void } | null>(null);
  const forget = () => {
    asked.current?.stop();
    asked.current = null;
  };

  useEffect(
    () => () => {
      const was = asked.current;
      asked.current = null;
      if (!was) return;
      was.stop();
      if (!focusFell()) return;
      const target = landingFor(was.around);
      if (target) land(target);
    },
    [],
  );

  const again = async (retry: () => Promise<{ isError: boolean }>) => {
    forget();
    asked.current = {
      around: ancestorsOf(at.current),
      stop: onElsewhere(() => at.current, forget),
    };
    try {
      if ((await retry()).isError) forget();
    } catch {
      forget();
    }
  };

  return { at, again };
}
