/**
 * The key a send to the dashboard channel carries. The brain treats two sends
 * with one key as one message, so a retry of the same words to the same place
 * reuses its key, and anything else gets a new one: an edited retry under the
 * old key would be answered with the message that was stored before the edit,
 * and a start retried with another agent with the conversation the first
 * agent was given.
 */
import { useRef } from "react";

/** Ctrl+Enter, or ⌘+Enter on a Mac: Enter alone is a new line. */
export function isSend(e: { key: string; metaKey: boolean; ctrlKey: boolean }): boolean {
  return e.key === "Enter" && (e.metaKey || e.ctrlKey);
}

export function useSendKeys() {
  const last = useRef<{ text: string; to: string; key: string } | null>(null);
  return {
    /**
     * The key for sending this text to `to` (who answers a start, or the
     * conversation a reply is in): the last one's again only for both the same.
     */
    keyFor(text: string, to = ""): string {
      let l = last.current;
      if (l?.text !== text || l.to !== to) {
        l = { text, to, key: crypto.randomUUID() };
        last.current = l;
      }
      return l.key;
    },
    /** The send went through: the next one is new, even with the same words. */
    done(): void {
      last.current = null;
    },
  };
}
