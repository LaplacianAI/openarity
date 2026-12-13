/**
 * A long list shown folded: its first rows, and a way to see the rest. Once
 * opened the button that opened it is gone, so focus moves to the rows.
 */
import { useEffect, useRef, useState } from "react";

/** A list longer than this shows its first rows and a way to see the rest. */
export const FOLD = 10;

export function useFold<T>(items: T[]) {
  const [all, setAll] = useState(false);
  const body = useRef<HTMLDivElement>(null);
  // Only a press moves focus: rows drawn open for any other reason leave it.
  const opened = useRef(false);
  useEffect(() => {
    if (all && opened.current) body.current?.focus();
  }, [all]);
  return {
    shown: all ? items : items.slice(0, FOLD),
    folded: items.length > FOLD && !all,
    open: () => {
      opened.current = true;
      setAll(true);
    },
    body,
  };
}
