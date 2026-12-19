/**
 * How a screen says where its read stands. A screen waits for its data, never
 * for its last read to succeed: a refetch that fails keeps the data read
 * before, and a screen that went away on it would take an open sheet with it.
 *
 *   <Settled query={bots} what="the bots" loading="Loading bots">
 *     {(data) => <BotsTable bots={data.items} />}
 *   </Settled>
 *
 * Settled is the whole contract: Unsettled until there is data, then the
 * data, with a line above it when a refresh fails and, for a paged read, one
 * below it when its next page fails. A screen that has to decide more itself
 * before its data (the channel page, which first finds its channel) uses
 * Unsettled and RefreshFailed directly.
 */
import { RotateCw, TriangleAlert } from "lucide-react";
import { type ReactNode, useState } from "react";

import { ErrorState, reasonOf } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { landingFor, useFocusRescue } from "@/lib/focus";

/** A read, as useQuery gives it. */
export type Read = {
  data?: unknown;
  isError: boolean;
  error: Error | null;
  isFetching: boolean;
  isRefetching: boolean;
  /** Whether a read is out: "paused" when it waits to be back online. */
  fetchStatus: "fetching" | "paused" | "idle";
  /** When this read last failed; 0 when it never has. Another key's read starts at 0. */
  errorUpdatedAt: number;
  /** Reads again; whether that failed too. */
  refetch: () => Promise<{ isError: boolean }>;
};

/** A read in pages, as useInfiniteQuery gives it. */
export type PagedRead = Read & {
  /** Whether its last failure was reading its next page. */
  isFetchNextPageError: boolean;
};

function isPaged(read: Read): read is PagedRead {
  return "isFetchNextPageError" in read;
}

/**
 * A read's failure, held while it is tried again. A read with nothing in
 * hand that is read again is "pending" afresh, its error gone, until that
 * read ends; the failure, and the retry the person pressed, stay shown
 * meanwhile rather than giving way to a skeleton and back. A retry waiting
 * to be back online is still out, so the failure stays then too. Held only
 * for the read that failed: another key's read (a team or channel switched
 * to) never failed, and shows as its own. Null while well.
 */
function useFailure(query: Read): { error: Error | null; busy: boolean } | null {
  const [held, setHeld] = useState<{ error: Error | null; at: number } | null>(null);
  const out = query.fetchStatus !== "idle";
  const same = held !== null && held.at === query.errorUpdatedAt;
  if (query.isError && (!same || held.error !== query.error)) {
    setHeld({ error: query.error, at: query.errorUpdatedAt });
  } else if (!query.isError && held !== null && (!out || !same)) {
    setHeld(null);
  }
  if (query.isError) return { error: query.error, busy: out };
  if (same && out) return { error: held.error, busy: true };
  return null;
}

/** Where focus goes when a failure and its retry go once the read works. */
const landing = ({ around }: { around: Element[] }) => landingFor(around);

/**
 * A retry whose control keeps focus: kept on it while the read goes again,
 * put back if it fell and the read failed again, and moved to the nearest
 * named part of the page once the read works and the control goes.
 */
function useRetry<E extends HTMLElement>() {
  const rescue = useFocusRescue<E>(landing);
  const again = async (retry: () => Promise<{ isError: boolean }>) => {
    rescue.arm();
    try {
      // Failed again: the control stays, and has focus back if it lost it.
      if ((await retry()).isError) rescue.settle(({ control }) => control);
    } catch {
      rescue.disarm();
    }
  };
  return { at: rescue.own, again };
}

/**
 * A read not yet in hand: a skeleton while it loads, the error and a retry
 * once it fails, kept through the retry. Both are said in one polite live
 * region that stays from the first skeleton to the error, so the error is a
 * change in it, which a screen reader reads out; a region drawn with its
 * text already in it often isn't. Polite, as with the brain down a page's
 * reads fail together, and alerts would talk over each other.
 */
export function Unsettled({
  query,
  what,
  loading,
  rows = 2,
}: {
  query: Read;
  /** What failed to load, as the error says it: "the bots of Acme". */
  what: string;
  /** The skeleton's name for a screen reader: "Loading bots". */
  loading: string;
  /** How many skeleton rows stand in for it. */
  rows?: number;
}) {
  const { at, again } = useRetry<HTMLDivElement>();
  const failed = useFailure(query);
  return (
    <div ref={at} role="status" aria-label={failed ? undefined : loading}>
      {failed ? (
        <ErrorState
          live={false}
          what={what}
          error={failed.error ?? new Error("The read failed, and the brain gave no reason.")}
          onRetry={() => void again(() => query.refetch())}
          retrying={failed.busy}
        />
      ) : (
        <div className="space-y-1">
          {Array.from({ length: rows }, (_, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: fixed placeholders that never reorder
            <Skeleton key={i} className="h-10 w-full" />
          ))}
        </div>
      )}
    </div>
  );
}

/** One line saying a read failed, beside what is still shown, with a retry when it has one. */
function FailedLine({
  text,
  why,
  retry,
}: {
  text: string;
  why: string | null;
  retry?: { busy: boolean; run: () => Promise<{ isError: boolean }> };
}) {
  const { at, again } = useRetry<HTMLDivElement>();
  return (
    <div
      ref={at}
      className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-md bg-failed/6 px-3 py-2 text-sm"
    >
      <TriangleAlert aria-hidden className="size-4 shrink-0 text-failed" />
      <span className="min-w-0 flex-1">
        {text}
        {why ? <span className="text-muted-foreground"> {why}</span> : null}
      </span>
      {retry ? (
        <Button
          type="button"
          size="sm"
          variant="ghost"
          loading={retry.busy}
          onClick={() => void again(retry.run)}
        >
          <RotateCw aria-hidden />
          Try again
        </Button>
      ) : null}
    </div>
  );
}

/**
 * A read that failed, beside whatever is shown: over what it read before,
 * that it may be out of date; with nothing read, where no Unsettled says so
 * (who waits on each channel, the team's members), that it could not be read.
 * A next page that failed is LoadMoreFailed's to say.
 *
 * Its polite live region is always there, empty while the read is well and
 * taking no room, so a failure is a change in it, which is read out. Polite,
 * not an alert: with the brain down, a page's reads fail together.
 */
export function RefreshFailed({ query, what }: { query: Read; what: string }) {
  const failed = useFailure(query);
  const shown = failed !== null && !(isPaged(query) && query.isFetchNextPageError);
  return (
    <div role="status" className="empty:absolute">
      {shown ? (
        <FailedLine
          text={
            query.data === undefined
              ? `Couldn't read ${what}.`
              : `Couldn't refresh ${what}: what is shown may be out of date.`
          }
          why={reasonOf(failed.error)}
          retry={{ busy: failed.busy, run: () => query.refetch() }}
        />
      ) : null}
    </div>
  );
}

/**
 * A next page that failed, under what was read. It has no retry of its own:
 * the list's Load more, still there, reads that page alone again, and its
 * press is what this answers.
 */
export function LoadMoreFailed({ query }: { query: PagedRead }) {
  if (!query.isFetchNextPageError) return null;
  return (
    <div role="status">
      <FailedLine
        text="Couldn't load the next page; Load more tries again."
        why={reasonOf(query.error)}
      />
    </div>
  );
}

/** A read's data once it is in hand, with where its later reads stand; Unsettled until then. */
export function Settled<T>({
  query,
  what,
  loading,
  rows,
  children,
}: {
  query: Read & { data: T | undefined };
  what: string;
  loading: string;
  rows?: number;
  children: (data: T) => ReactNode;
}) {
  if (query.data === undefined) {
    return <Unsettled query={query} what={what} loading={loading} rows={rows} />;
  }
  return (
    <>
      <RefreshFailed query={query} what={what} />
      {children(query.data)}
      {isPaged(query) ? <LoadMoreFailed query={query} /> : null}
    </>
  );
}
