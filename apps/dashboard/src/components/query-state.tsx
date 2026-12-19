/**
 * A read not yet in hand: a skeleton while it loads, the error and a retry
 * once it fails. A screen returns this until it has data, never on whether
 * the last read succeeded: a refetch that fails keeps the data read before,
 * and a screen that went away on it would take an open sheet with it.
 *
 *   if (bots.data === undefined) return <Unsettled query={bots} what="the bots" loading="Loading bots" />;
 *
 * Once it has data, a read that fails again is said by RefreshFailed, over
 * what is still shown.
 */
import { RotateCw, TriangleAlert } from "lucide-react";

import { ErrorState } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

type Read = {
  data?: unknown;
  isError: boolean;
  error: Error | null;
  isRefetching: boolean;
  refetch: () => unknown;
};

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
 * A read that failed, said in one line with a retry, beside whatever is
 * shown: over what it read before, that it may be out of date; with nothing
 * read, that it could not be. Nothing is taken off the screen, and nothing
 * is said while the read is well.
 */
export function RefreshFailed({ query, what }: { query: Read; what: string }) {
  if (!query.isError) return null;
  const why = query.error?.message.trim();
  return (
    <div
      role="alert"
      className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-md bg-failed/6 px-3 py-2 text-sm"
    >
      <TriangleAlert aria-hidden className="size-4 shrink-0 text-failed" />
      <span className="min-w-0 flex-1">
        {query.data === undefined
          ? `Couldn't read ${what}.`
          : `Couldn't refresh ${what}: what is shown may be out of date.`}
        {why ? <span className="text-muted-foreground"> {why}</span> : null}
      </span>
      <Button
        type="button"
        size="sm"
        variant="ghost"
        loading={query.isRefetching}
        onClick={() => void query.refetch()}
      >
        <RotateCw aria-hidden />
        Try again
      </Button>
    </div>
  );
}
