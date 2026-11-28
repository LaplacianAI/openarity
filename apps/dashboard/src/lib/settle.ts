import { useEffect, useRef, useState } from "react";

/** How long typing pauses before a search asks the brain. */
export const SEARCH_PAUSE_MS = 200;

/**
 * The value as it was once it stopped changing for `ms`, and its key. It
 * changes when the key does: a string is its own key; any other value names
 * one, as it may be a new object each render.
 */
export function useSettled(value: string, ms: number): [string, string];
export function useSettled<T>(value: T, ms: number, key: string): [T, string];
export function useSettled<T>(value: T, ms: number, key: string = String(value)): [T, string] {
  const [settled, setSettled] = useState({ key, value });
  const latest = useRef(value);
  latest.current = value;
  useEffect(() => {
    const timer = setTimeout(() => setSettled({ key, value: latest.current }), ms);
    return () => clearTimeout(timer);
  }, [key, ms]);
  return [settled.value, settled.key];
}
