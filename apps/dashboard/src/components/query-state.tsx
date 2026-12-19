/**
 * A read not yet in hand: a skeleton while it loads, the error and a retry
 * once it fails. A screen returns this until its query succeeds:
 *
 *   if (!bots.isSuccess) return <Unsettled query={bots} what="the bots" loading="Loading bots" />;
 */
import { ErrorState } from "@/components/states";
import { Skeleton } from "@/components/ui/skeleton";

type Read = {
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
  if (query.isError && query.error) {
    return (
      <ErrorState
        what={what}
        error={query.error}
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
