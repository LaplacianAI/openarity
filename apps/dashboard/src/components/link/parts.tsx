/** What the pages about linking a computer share. */
import type { ReactNode } from "react";

import type { Team } from "@/api/types";
import { EntryFrame } from "@/components/entry-frame";
import { ErrorState } from "@/components/states";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";

export function Loading({ what }: { what: string }) {
  return (
    <div role="status" className="space-y-3">
      <span className="sr-only">{what}</span>
      <Skeleton aria-hidden className="h-4 w-3/4" />
      <Skeleton aria-hidden className="h-4 w-2/3" />
      <Skeleton aria-hidden className="h-9 w-full" />
    </div>
  );
}

/** A read, as far as a page that waits for it has to know it. */
type Read = { isError: boolean; isFetching: boolean; error: unknown; refetch: () => unknown };

/** The page while what it is about is read, or could not be. */
export function Reading({
  title,
  why,
  what,
  read,
  notYou,
}: {
  title: string;
  why: string;
  /** What is read, as a phrase: "your teams". */
  what: string;
  read: Read;
  notYou: ReactNode;
}) {
  return (
    <EntryFrame title={title} why={why}>
      {read.isError ? (
        <ErrorState
          what={what}
          error={read.error}
          onRetry={() => void read.refetch()}
          retrying={read.isFetching}
        />
      ) : (
        <Loading what={`Looking for ${what}`} />
      )}
      {notYou}
    </EntryFrame>
  );
}

export function TeamSelect({
  teams,
  value,
  onChange,
}: {
  teams: Pick<Team, "id" | "name">[];
  value: string;
  onChange: (id: string) => void;
}) {
  return (
    <div className="space-y-1.5">
      <span id="link-team" className="block text-sm font-medium">
        Team
      </span>
      <Select value={value} onValueChange={onChange}>
        <SelectTrigger aria-labelledby="link-team" className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {teams.map((t) => (
            <SelectItem key={t.id} value={t.id}>
              {t.name}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  );
}
