import { ChevronRight } from "lucide-react";
import { Fragment } from "react";

import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { shortPath } from "@/lib/handovers";

/**
 * A chain's agents in order, a chevron between. `short` leaves out the middle
 * of a long one, which its place then names to a pointer and to the keyboard.
 */
export function AgentPath({ path, short = false }: { path: readonly string[]; short?: boolean }) {
  const shown: readonly (string | null)[] = short ? shortPath(path) : path;
  const gap = shown.indexOf(null);
  const left = gap < 0 ? [] : path.slice(gap, path.length - (shown.length - gap - 1));
  return (
    <span className="inline-flex min-w-0 max-w-full flex-wrap items-center gap-x-1">
      {shown.map((name, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: an agent may come twice, so its place is what tells it apart
        <Fragment key={i}>
          {i > 0 ? (
            <>
              <ChevronRight aria-hidden className="size-3 shrink-0" />
              <span className="sr-only">then</span>
            </>
          ) : null}
          {name === null ? (
            <LeftOut names={left} />
          ) : (
            <span title={name} className="max-w-40 truncate text-foreground">
              {name}
            </span>
          )}
        </Fragment>
      ))}
    </span>
  );
}

function LeftOut({ names }: { names: readonly string[] }) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          className="rounded text-foreground underline decoration-dotted underline-offset-4 focus-visible:outline-2 focus-visible:outline-ring"
        >
          {names.length} more
        </button>
      </TooltipTrigger>
      <TooltipContent className="max-w-72">{names.join(", then ")}</TooltipContent>
    </Tooltip>
  );
}
