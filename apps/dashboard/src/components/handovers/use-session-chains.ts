import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";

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
  /** Why the last read that ended failed, kept while another is on its way; null when it did not. */
  error: Error | null;
  retry: () => void;
  /** The reader asked for another read, and it has not ended. */
  retrying: boolean;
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
  const { refetch, isFetching } = query;
  useEffect(() => {
    if (signal === "") return;
    const t = setTimeout(() => void refetch(), SETTLES_MS);
    return () => clearTimeout(t);
  }, [signal, refetch]);
  // Reading again after a first read that failed starts the query over, its
  // error gone until that one ends too: what is said of it would blink.
  const of = `${teamId}/${sessionId}`;
  const [last, setLast] = useState<{ of: string; error: Error } | null>(null);
  const kept = query.isSuccess || last?.of !== of ? null : last.error;
  const error = query.error ?? kept;
  if (error !== (last?.error ?? null)) setLast(error && { of, error });
  // The conversation a retry was asked in, until no read of it is on its way:
  // a signal's read may take the place of the one asked for.
  const [asked, setAsked] = useState<string | null>(null);
  useEffect(() => {
    if (!isFetching) setAsked(null);
  }, [isFetching]);
  return {
    chains: query.data?.items ?? NO_CHAINS,
    error: signal === "" ? null : error,
    retry: () => {
      setAsked(of);
      void refetch();
    },
    retrying: asked === of && isFetching,
  };
}

export const NO_CHAINS: SessionChain[] = [];
