/** What the pages about linking a computer share. */
import type { Team } from "@/api/types";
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
