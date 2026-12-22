import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";

import { listSessionChains } from "@/api";
import { isRefusal } from "@/api/client";
import type { SessionChain } from "@/api/types";

/** How often a chain at work is read again: a refusal or a stop sends the page nothing. */
const AT_WORK_EVERY_MS = 10_000;
/** How long a signal must hold still before it is read on: a conversation opening replays many. */
const SETTLES_MS = 300;

export const chainsKey = (teamId: string, sessionId: string) => [
  "sessions",
  teamId,
  sessionId,
  "chains",
];

export type ChainsRead = {
  /** As last read; empty until they are. */
  chains: SessionChain[];
  /** Why the last read failed; null when it did not. */
  error: Error | null;
  retry: () => void;
};

/**
 * A conversation's chains, read once something in it was handed over (an
 * empty `signal` is nothing, and reads nothing), again whenever `signal`
 * changes, and every ten seconds while one is at work or could not be read.
 * One the brain refused is not asked for again by itself.
 */
export function useSessionChains(teamId: string, sessionId: string, signal: string): ChainsRead {
  const query = useQuery({
    queryKey: chainsKey(teamId, sessionId),
    queryFn: () => listSessionChains(teamId, sessionId),
    enabled: signal !== "",
    refetchInterval: (q) => {
      if (isRefusal(q.state.error)) return false;
      const wanted = q.state.error !== null || q.state.data?.items.some((c) => c.at_work);
      return wanted ? AT_WORK_EVERY_MS : false;
    },
  });
  const { refetch } = query;
  useEffect(() => {
    if (signal === "") return;
    const t = setTimeout(() => void refetch(), SETTLES_MS);
    return () => clearTimeout(t);
  }, [signal, refetch]);
  return {
    chains: query.data?.items ?? NO_CHAINS,
    error: signal === "" ? null : query.error,
    retry: () => void refetch(),
  };
}

export const NO_CHAINS: SessionChain[] = [];
