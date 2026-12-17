/**
 * The agent a person last chose to answer what they start in a team, kept in
 * the browser per team. Read through a store, so every box showing the choice
 * (Ask the team, a new conversation, ⌘K) reads the same one as it changes,
 * in this tab and in another.
 *
 * Three states: nothing kept (undefined), the choice cleared (null), or an
 * agent. Cleared is not "nothing kept": a person who cleared it, or whose
 * agent the brain refused, is not given the team's hub agent back unasked.
 */
import { useSyncExternalStore } from "react";

import type { Picked } from "@/components/picker";

export type Kept = Picked | null | undefined;

const PREFIX = "openarity:answerer:";
const keyOf = (teamId: string) => `${PREFIX}${teamId}`;

/** Read once per team, then kept here: a snapshot must not change between reads. */
const cache = new Map<string, Kept>();
const listeners = new Set<() => void>();

/** An agent as kept: anything else in storage is read as nothing kept. */
function isPicked(p: unknown): p is Picked {
  return (
    typeof p === "object" &&
    p !== null &&
    "id" in p &&
    typeof p.id === "string" &&
    "name" in p &&
    typeof p.name === "string"
  );
}

function parse(raw: string | null): Kept {
  if (raw === null) return undefined;
  try {
    const p: unknown = JSON.parse(raw);
    if (p === null) return null;
    return isPicked(p) ? { id: p.id, name: p.name } : undefined;
  } catch {
    return undefined;
  }
}

function read(teamId: string): Kept {
  if (!cache.has(teamId)) {
    let raw: string | null = null;
    try {
      raw = window.localStorage.getItem(keyOf(teamId));
    } catch {
      // Storage refused: nothing is kept but what this page chose.
    }
    cache.set(teamId, parse(raw));
  }
  return cache.get(teamId);
}

function notify() {
  for (const l of listeners) l();
}

/** Keeps the choice for this team, or clears it with null. */
export function keepAnswerer(teamId: string, p: Picked | null) {
  cache.set(teamId, p);
  try {
    window.localStorage.setItem(keyOf(teamId), JSON.stringify(p));
  } catch {
    // Storage refused: the choice lasts as long as the page.
  }
  notify();
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  // Another tab's choice: read again when it is next asked for.
  const onStorage = (e: StorageEvent) => {
    if (e.key === null) cache.clear();
    else if (e.key.startsWith(PREFIX)) cache.delete(e.key.slice(PREFIX.length));
    else return;
    listener();
  };
  window.addEventListener("storage", onStorage);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("storage", onStorage);
  };
}

/** The choice kept for a team; nothing is read for no team. */
export function useKeptAnswerer(teamId: string | null): Kept {
  return useSyncExternalStore(
    subscribe,
    () => (teamId === null ? undefined : read(teamId)),
    () => undefined,
  );
}

/** For tests: forget what was read, so a cleared localStorage is read again. */
export function forgetKeptAnswerers() {
  cache.clear();
}
