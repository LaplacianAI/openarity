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
 * data, with a line above it when a refresh fails and one below it when
 * reading more fails. A screen that has to decide more itself before its data
 * (the channel page, the list) uses Unsettled and RefreshFailed directly.
 */
import { RotateCw, TriangleAlert } from "lucide-react";
import { type ReactNode, useRef } from "react";

import { ErrorState } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

type Read = {
  data?: unknown;
  isError: boolean;
  error: Error | null;
  isRefetching: boolean;
  refetch: () => unknown;
  /** An infinite read whose last failure was reading its next page. */
  isFetchNextPageError?: boolean;
  isFetchingNextPage?: boolean;
  fetchNextPage?: () => unknown;
};

/** A read not yet in hand: a skeleton while it loads, the error and a retry once it fails. */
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
  if (query.isError) {
    return (
      <ErrorState
        what={what}
        error={query.error ?? new Error("The read failed, and the brain gave no reason.")}
        onRetry={() => query.refetch()}
        retrying={query.isRefetching}
      />
    );
  }
  return (
    <div className="space-y-1" role="status" aria-label={loading}>
      {Array.from({ length: rows }, (_, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: fixed placeholders that never reorder
        <Skeleton key={i} className="h-10 w-full" />
      ))}
    </div>
  );
}

/**
 * One line saying a read failed, with a retry, beside what is still shown.
 * It is a polite status, not an alert: with the brain down, a page's several
 * reads fail together, and each line waits its turn to be read out. A retry
 * that works moves focus to what it refreshed, as the line and its button go.
 */
function FailedLine({
  text,
  why,
  busy,
  retry,
}: {
  text: string;
  why: string | undefined;
  busy: boolean;
  retry: () => unknown;
}) {
  const line = useRef<HTMLDivElement>(null);
  const again = async () => {
    const after = line.current?.nextElementSibling ?? line.current?.parentElement;
    const result = (await retry()) as { isError?: boolean } | undefined;
    // Focus is on the line's own button, which goes with it once the read works.
    const held =
      document.activeElement === document.body || line.current?.contains(document.activeElement);
    if (!result?.isError && held && after instanceof HTMLElement) {
      if (!after.hasAttribute("tabindex")) after.setAttribute("tabindex", "-1");
      after.focus();
    }
  };
  return (
    <div
      ref={line}
      role="status"
      className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-md bg-failed/6 px-3 py-2 text-sm"
    >
      <TriangleAlert aria-hidden className="size-4 shrink-0 text-failed" />
      <span className="min-w-0 flex-1">
        {text}
        {why ? <span className="text-muted-foreground"> {why}</span> : null}
      </span>
      <Button type="button" size="sm" variant="ghost" loading={busy} onClick={() => void again()}>
        <RotateCw aria-hidden />
        Try again
      </Button>
    </div>
  );
}

/**
 * A read that failed, beside whatever is shown: over what it read before,
 * that it may be out of date; with nothing read, where no Unsettled says so
 * (who waits on each channel, the team's members), that it could not be read.
 * A next page that failed is LoadMoreFailed's to say. Nothing while the read
 * is well.
 */
export function RefreshFailed({ query, what }: { query: Read; what: string }) {
  if (!query.isError || query.isFetchNextPageError) return null;
  return (
    <FailedLine
      text={
        query.data === undefined
          ? `Couldn't read ${what}.`
          : `Couldn't refresh ${what}: what is shown may be out of date.`
      }
      why={query.error?.message.trim()}
      busy={query.isRefetching}
      retry={() => query.refetch()}
    />
  );
}

/** A next page that failed to load, under what was read: its retry reads that page alone. */
export function LoadMoreFailed({ query, what }: { query: Read; what: string }) {
  if (!query.isFetchNextPageError || !query.fetchNextPage) return null;
  const more = query.fetchNextPage;
  return (
    <FailedLine
      text={`Couldn't load more of ${what}.`}
      why={query.error?.message.trim()}
      busy={Boolean(query.isFetchingNextPage)}
      retry={() => more()}
    />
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
      <LoadMoreFailed query={query} what={what} />
    </>
  );
}
