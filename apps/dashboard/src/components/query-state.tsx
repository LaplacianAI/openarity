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
import { type ReactNode, useEffect, useRef } from "react";

import { ErrorState } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

/** A read, as useQuery gives it. */
export type Read = {
  data?: unknown;
  isError: boolean;
  error: Error | null;
  isRefetching: boolean;
  refetch: () => unknown;
};

/** A read in pages, as useInfiniteQuery gives it. */
export type PagedRead = Read & {
  /** Whether its last failure was reading its next page. */
  isFetchNextPageError: boolean;
};

function isPaged(read: Read): read is PagedRead {
  return "isFetchNextPageError" in read;
}

/** Elements worth focus once what they hold is read again: they have a name. */
const LANDMARK = "section, [role=tabpanel], [role=dialog], [role=region], main";

/**
 * Focus for a retry whose button goes once the retry works: the line holding
 * it goes, and focus would fall to the page. When the line goes after a retry
 * from it, focus moves to the nearest named part of the page still standing
 * around where it was, which the read refreshed. That is chosen once the page
 * has drawn what it read, never before: what the line sat in may be gone too.
 * Only if focus fell; a retry that fails again leaves the line, and focus on
 * it. A part given tabindex for this loses it again once focus moves on.
 */
export function useFocusAfterRetry<E extends HTMLElement>() {
  const at = useRef<E>(null);
  // The line's ancestors when its retry was asked for, while that retry may yet work.
  const asked = useRef<HTMLElement[] | null>(null);
  useEffect(
    () => () => {
      const around = asked.current;
      asked.current = null;
      if (!around) return;
      const now = document.activeElement;
      if (now !== null && now !== document.body) return;
      const standing = around.filter((n) => n.isConnected);
      const target = standing.find((n) => n.matches(LANDMARK)) ?? standing[0];
      if (!target) return;
      if (!target.hasAttribute("tabindex")) {
        target.setAttribute("tabindex", "-1");
        target.addEventListener("blur", () => target.removeAttribute("tabindex"), { once: true });
      }
      target.focus();
    },
    [],
  );
  const again = async (retry: () => unknown) => {
    const around: HTMLElement[] = [];
    for (let n = at.current?.parentElement; n; n = n.parentElement) around.push(n);
    asked.current = around;
    const result = (await retry()) as { isError?: boolean } | undefined;
    // Failed again: the line stays, and a later read that works moves nothing.
    if (result?.isError) asked.current = null;
  };
  return { at, again };
}

/**
 * A read not yet in hand: a skeleton while it loads, the error and a retry
 * once it fails. The error is a polite status: with the brain down a page's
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
  const { at, again } = useFocusAfterRetry<HTMLDivElement>();
  if (query.isError) {
    return (
      <div ref={at}>
        <ErrorState
          polite
          what={what}
          error={query.error ?? new Error("The read failed, and the brain gave no reason.")}
          onRetry={() => void again(() => query.refetch())}
          retrying={query.isRefetching}
        />
      </div>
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
 * One line saying a read failed, beside what is still shown, with a retry
 * when it has one. It is a polite status, not an alert: with the brain down,
 * a page's several reads fail together, and each line waits its turn.
 */
function FailedLine({
  text,
  why,
  retry,
}: {
  text: string;
  why: string | undefined;
  retry?: { busy: boolean; run: () => unknown };
}) {
  const { at, again } = useFocusAfterRetry<HTMLDivElement>();
  return (
    <div
      ref={at}
      role="status"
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
 * A next page that failed is LoadMoreFailed's to say. Nothing while the read
 * is well.
 */
export function RefreshFailed({ query, what }: { query: Read; what: string }) {
  if (!query.isError || (isPaged(query) && query.isFetchNextPageError)) return null;
  return (
    <FailedLine
      text={
        query.data === undefined
          ? `Couldn't read ${what}.`
          : `Couldn't refresh ${what}: what is shown may be out of date.`
      }
      why={query.error?.message.trim()}
      retry={{ busy: query.isRefetching, run: () => query.refetch() }}
    />
  );
}

/**
 * A next page that failed, under what was read. It has no retry of its own:
 * the list's Load more, still there, reads that page alone again.
 */
export function LoadMoreFailed({ query }: { query: PagedRead }) {
  if (!query.isFetchNextPageError) return null;
  const why = query.error?.message.trim();
  return (
    <FailedLine text="Couldn't load the next page; Load more tries again." why={why || undefined} />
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
