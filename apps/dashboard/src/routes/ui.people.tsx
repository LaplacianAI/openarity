/**
 * The team's people: who waits to be let in, then everyone, each with their
 * accounts on the team's channels and when they last spoke on one.
 */
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { Search } from "lucide-react";
import { useEffect, useEffectEvent, useState } from "react";

import { listPeople } from "@/api";
import { useTeamChannels } from "@/api/channels";
import { nextCursorOf } from "@/api/client";
import { usePermissions } from "@/api/permissions";
import { useCurrentTeam } from "@/api/session";
import type { PeopleFilter, Person, PersonKind } from "@/api/types";
import { PlatformMark } from "@/components/channels/platform";
import { Time } from "@/components/facts";
import { FilterChip } from "@/components/filter-chip";
import { Settled } from "@/components/query-state";
import { ForbiddenState } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { EmptyState, LoadMore, Mono, PageHeader } from "@/components/ui-bits";
import { WaitingQueue } from "@/components/waiting-queue";
import { DASHBOARD } from "@/lib/channels";
import { count } from "@/lib/runs";

/** The filters in the address, so a filtered list can be linked to and comes back on reload. */
export type PeopleSearch = {
  q?: string | undefined;
  kind?: PersonKind | undefined;
  channel?: string | undefined;
};

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** What the address holds, read as filters: anything else is no filter. */
export function peopleSearch(search: Record<string, unknown>): PeopleSearch {
  const q = typeof search.q === "string" && search.q.trim() !== "" ? search.q : undefined;
  const kind = search.kind === "signin" || search.kind === "channel" ? search.kind : undefined;
  const channel =
    typeof search.channel === "string" && UUID.test(search.channel) ? search.channel : undefined;
  return { q, kind, channel };
}

export const Route = createFileRoute("/ui/people")({
  validateSearch: peopleSearch,
  component: People,
});

// Accounts are phone numbers and platform ids: read as a channel's senders are.
const READ = "channel:read";
const APPROVE = "sender:approve";

/** How long typing rests before the search is asked of the brain. */
const TYPING_REST_MS = 250;

/** "Any channel" in the channel filter; a channel's id is never this. */
const ANY = "any";

function People() {
  const { teamId } = useCurrentTeam();
  const perms = usePermissions(teamId);
  const canRead = perms.can(READ);
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const set = (next: PeopleSearch) => void navigate({ search: next, replace: true });

  return (
    <div className="space-y-5">
      <PageHeader
        title="People"
        description="Everyone in the team: those who sign in, and those a channel let in. A person's accounts are who they are on the team's channels; every bot of the team answers them, and may write to them."
      />
      {!teamId ? (
        <EmptyState title="No team" body="Join or create a team to see its people." />
      ) : perms.isPending ? null : !canRead ? (
        <ForbiddenState what="the team's people" permission={READ} />
      ) : (
        <div className="space-y-8">
          <WaitingQueue teamId={teamId} canApprove={perms.can(APPROVE)} />
          <Everyone teamId={teamId} search={search} onSearch={set} />
        </div>
      )}
    </div>
  );
}

function Everyone({
  teamId,
  search,
  onSearch,
}: {
  teamId: string;
  search: PeopleSearch;
  onSearch: (next: PeopleSearch) => void;
}) {
  const filter: PeopleFilter = { q: search.q, kind: search.kind, channel: search.channel };
  const people = useInfiniteQuery({
    queryKey: ["people", teamId, filter],
    queryFn: ({ pageParam }) => listPeople(teamId, filter, pageParam),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
    // A new filter keeps the rows already shown until its own arrive, so
    // typing does not blank the table at each rest.
    placeholderData: keepPreviousData,
  });
  const filtered = Boolean(search.q || search.kind || search.channel);
  const clear = () => onSearch({});

  return (
    <section aria-labelledby="everyone" className="space-y-3">
      <h2 id="everyone" className="text-base font-medium">
        Everyone
      </h2>
      <Filters teamId={teamId} search={search} onSearch={onSearch} />
      <Settled query={people} what="the team's people" loading="Loading the team's people">
        {(data) => {
          const all = data.pages.flatMap((p) => p.items);
          if (all.length === 0) {
            return filtered ? (
              <EmptyState
                title="Nobody matches"
                body="No one in the team has that name or email, comes in that way, or has an account on that channel."
                action={
                  <Button size="sm" variant="outline" onClick={clear}>
                    Show everyone
                  </Button>
                }
              />
            ) : (
              <EmptyState title="Nobody yet" body="The team has no members." />
            );
          }
          return (
            <div aria-busy={people.isPlaceholderData || undefined}>
              <Table stack="md" aria-label="The team's people">
                <TableHeader>
                  <tr>
                    <TableHead>Person</TableHead>
                    <TableHead>Role</TableHead>
                    <TableHead>Accounts</TableHead>
                    <TableHead>Last spoke</TableHead>
                  </tr>
                </TableHeader>
                <TableBody>
                  {all.map((p) => (
                    <PersonRow key={p.user_id} person={p} />
                  ))}
                </TableBody>
              </Table>
              <LoadMore
                hasMore={Boolean(people.hasNextPage)}
                loading={people.isFetchingNextPage}
                onClick={() => people.fetchNextPage()}
                loadedLabel={count(all.length, "person", "people")}
              />
            </div>
          );
        }}
      </Settled>
    </section>
  );
}

function PersonRow({ person: p }: { person: Person }) {
  return (
    <TableRow>
      <TableCell className="md:max-w-0 md:w-1/4 stacked:w-auto stacked:max-w-none">
        <span className="block truncate font-medium">{p.name || "No name"}</span>
        <span className="block truncate text-xs text-muted-foreground">
          {p.email && p.email !== p.name
            ? p.email
            : p.channel_user
              ? "Let in from a channel"
              : null}
        </span>
      </TableCell>
      <TableCell label="Role" className="whitespace-nowrap">
        {p.role}
      </TableCell>
      <TableCell label="Accounts">
        {p.accounts.length === 0 ? (
          <span className="text-xs text-muted-foreground">Dashboard only</span>
        ) : (
          <ul className="flex flex-wrap gap-1.5">
            {p.accounts.map((a) => (
              <li
                key={`${a.channel_id}:${a.sender_ref}`}
                className="inline-flex max-w-full items-center gap-1.5 rounded-full border border-border-strong px-2 py-0.5 text-xs"
              >
                <PlatformMark provider={a.provider} className="text-muted-foreground" />
                <span className="truncate">{a.channel_name}</span>
                <Mono className="truncate">{a.sender_ref}</Mono>
              </li>
            ))}
          </ul>
        )}
      </TableCell>
      <TableCell label="Last spoke" className="whitespace-nowrap text-muted-foreground">
        {p.last_spoke_at ? <Time iso={p.last_spoke_at} /> : "Never on a channel"}
      </TableCell>
    </TableRow>
  );
}

/** Search by name or email, how someone came in, and a channel they have an account on. */
function Filters({
  teamId,
  search,
  onSearch,
}: {
  teamId: string;
  search: PeopleSearch;
  onSearch: (next: PeopleSearch) => void;
}) {
  // What is typed stays here and reaches the address once typing rests: the
  // brain is asked once a word, not once a letter.
  const [typed, setTyped] = useState(search.q ?? "");
  const [synced, setSynced] = useState(search.q ?? "");
  if ((search.q ?? "") !== synced) {
    // The address changed from outside (back, Show everyone): the box follows it.
    setSynced(search.q ?? "");
    setTyped(search.q ?? "");
  }
  // The other filters as they are when the rest ends, not when it began.
  const commit = useEffectEvent((q: string) => {
    setSynced(q);
    onSearch({ ...search, q: q || undefined });
  });
  const current = search.q ?? "";
  useEffect(() => {
    const q = typed.trim();
    if (q === current) return;
    const rest = setTimeout(() => commit(q), TYPING_REST_MS);
    return () => clearTimeout(rest);
  }, [typed, current]);

  const channels = useTeamChannels(teamId);
  // The dashboard's channel has no accounts: whoever writes there signs in.
  const withAccounts = (channels.data?.items ?? []).filter((c) => c.provider !== DASHBOARD);
  const kinds: { label: string; kind: PersonKind | undefined }[] = [
    { label: "Everyone", kind: undefined },
    { label: "Sign in", kind: "signin" },
    { label: "From a channel", kind: "channel" },
  ];

  return (
    <div className="flex flex-wrap items-center gap-2">
      <div className="relative w-full sm:w-72">
        <Search
          aria-hidden
          className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
        />
        <Input
          type="search"
          aria-label="Search people by name or email"
          placeholder="Search by name or email"
          className="pl-8"
          value={typed}
          maxLength={200}
          onChange={(e) => setTyped(e.target.value)}
        />
      </div>
      <fieldset className="flex flex-wrap gap-2">
        <legend className="sr-only">How they came in</legend>
        {kinds.map((k) => (
          <FilterChip
            key={k.label}
            label={k.label}
            on={search.kind === k.kind}
            onClick={() => onSearch({ ...search, kind: k.kind })}
          />
        ))}
      </fieldset>
      {withAccounts.length > 0 || search.channel ? (
        <Select
          value={search.channel ?? ANY}
          onValueChange={(v) => onSearch({ ...search, channel: v === ANY ? undefined : v })}
        >
          <SelectTrigger size="sm" aria-label="Channel" className="h-8 rounded-full text-xs">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={ANY}>Any channel</SelectItem>
            {withAccounts.map((c) => (
              <SelectItem key={c.id} value={c.id}>
                {c.name}
              </SelectItem>
            ))}
            {search.channel && !withAccounts.some((c) => c.id === search.channel) ? (
              // A channel in the address the list does not hold (gone, or not read yet).
              <SelectItem value={search.channel}>A channel not listed</SelectItem>
            ) : null}
          </SelectContent>
        </Select>
      ) : null}
    </div>
  );
}
