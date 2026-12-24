/**
 * The team's people: who waits to be let in, then everyone, each with their
 * accounts on the team's channels and when they last spoke on one.
 */
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";

import { listPeople } from "@/api";
import { peopleKey, useTeamChannels } from "@/api/channels";
import { nextCursorOf } from "@/api/client";
import { CHANNEL_READ, usePermissions } from "@/api/permissions";
import { useCurrentTeam } from "@/api/session";
import type { PeopleFilter, Person, PersonKind } from "@/api/types";
import { ChannelChip } from "@/components/channels/channel-chip";
import { DebouncedSearch } from "@/components/debounced-search";
import { Time } from "@/components/facts";
import { FilterChip } from "@/components/filter-chip";
import { Settled } from "@/components/query-state";
import { ForbiddenState } from "@/components/states";
import { Button } from "@/components/ui/button";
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
import { onlyMembers } from "@/lib/channels";
import { NEVER_SPOKE, type PeopleSearch, peopleSearch } from "@/lib/people";
import { count } from "@/lib/runs";
import { MAX_QUERY_BYTES } from "@/lib/text";
import { cn } from "@/lib/utils";

export const Route = createFileRoute("/ui/people")({
  validateSearch: peopleSearch,
  component: People,
});

const APPROVE = "sender:approve";

/** "Any channel" in the channel filter; a channel's id is never this. */
const ANY = "any";

function People() {
  const { teamId } = useCurrentTeam();

  return (
    <div className="space-y-5">
      <PageHeader
        title="People"
        description="Everyone in the team: those who sign in, and those a channel let in. A person's accounts are who they are on the team's channels; every bot of the team answers them, and may write to them."
      />
      {teamId ? (
        <PeopleBody teamId={teamId} />
      ) : (
        <EmptyState title="No team" body="Join or create a team to see its people." />
      )}
    </div>
  );
}

/** The team's queue and its people, once the permissions say they may be read. */
function PeopleBody({ teamId }: { teamId: string }) {
  const perms = usePermissions(teamId);
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const set = (next: PeopleSearch) => void navigate({ search: next, replace: true });

  if (perms.isPending) return null;
  if (!perms.can(CHANNEL_READ)) {
    return <ForbiddenState what="the team's people" permission={CHANNEL_READ} />;
  }
  return (
    <div className="space-y-8">
      <WaitingQueue teamId={teamId} canApprove={perms.can(APPROVE)} />
      <Everyone teamId={teamId} search={search} onSearch={set} />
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
    queryKey: [...peopleKey(teamId), filter],
    queryFn: ({ pageParam }) => listPeople(teamId, filter, pageParam),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
    // A new filter keeps the rows already shown until its own arrive, so
    // typing does not blank the table at each rest.
    placeholderData: keepPreviousData,
  });
  const filtered = Boolean(search.q || search.kind || search.channel);
  // Narrowed to a channel, it is when they last spoke there.
  const spokeLabel = search.channel ? "Last spoke here" : "Last spoke";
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
            // Rows of the last filter stay, dimmed, until the new one's arrive.
            <div aria-busy={people.isPlaceholderData || undefined}>
              {/* Only the rows dim: Load more below keeps its own disabled look. */}
              <div
                data-slot="people-rows"
                className={cn(
                  "transition-opacity duration-150",
                  people.isPlaceholderData && "opacity-60",
                )}
              >
                <Table stack="md" aria-label="The team's people">
                  <TableHeader>
                    <tr>
                      <TableHead>Person</TableHead>
                      <TableHead>Role</TableHead>
                      <TableHead>Accounts</TableHead>
                      <TableHead>{spokeLabel}</TableHead>
                    </tr>
                  </TableHeader>
                  <TableBody>
                    {all.map((p) => (
                      <PersonRow key={p.user_id} person={p} spokeLabel={spokeLabel} />
                    ))}
                  </TableBody>
                </Table>
              </div>
              <LoadMore
                // The rows shown are the last filter's until its own arrive:
                // whether there is more is not known yet, and their cursor is
                // not this list's, so Load more stays, held, rather than
                // "End of list".
                hasMore={people.isPlaceholderData || Boolean(people.hasNextPage)}
                loading={people.isFetchingNextPage}
                disabled={people.isPlaceholderData}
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

function PersonRow({ person: p, spokeLabel }: { person: Person; spokeLabel: string }) {
  return (
    <TableRow>
      <TableCell className="md:max-w-0 md:w-1/4 stacked:w-auto stacked:max-w-none">
        <span className="block truncate font-medium">{p.name || "No name"}</span>
        <span className="block truncate text-xs text-muted-foreground">{underName(p)}</span>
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
              <li key={`${a.channel_id}:${a.sender_ref}`} className="max-w-full">
                <ChannelChip id={a.channel_id} name={a.channel_name} provider={a.provider}>
                  <Mono className="truncate">{a.sender_ref}</Mono>
                </ChannelChip>
              </li>
            ))}
          </ul>
        )}
      </TableCell>
      <TableCell label={spokeLabel} className="whitespace-nowrap text-muted-foreground">
        {p.last_spoke_at ? <Time iso={p.last_spoke_at} /> : NEVER_SPOKE}
      </TableCell>
    </TableRow>
  );
}

/** The line under a person's name: their email when it is not the name shown, else how they came in. */
function underName(p: Person): string | null {
  if (p.email && p.email !== p.name) return p.email;
  if (p.channel_user) return "Let in from a channel";
  return null;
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
  const channels = useTeamChannels(teamId);
  // The dashboard's channel has no accounts: whoever writes there signs in.
  const withAccounts = (channels.data?.items ?? []).filter((c) => !onlyMembers(c.provider));
  const kinds: { label: string; kind: PersonKind | undefined }[] = [
    { label: "Everyone", kind: undefined },
    { label: "Sign in", kind: "signin" },
    { label: "From a channel", kind: "channel" },
  ];

  return (
    <div className="flex flex-wrap items-center gap-2">
      <DebouncedSearch
        value={search.q ?? ""}
        onCommit={(q) => onSearch({ ...search, q: q || undefined })}
        label="Search people by name or email"
        placeholder="Search by name or email"
        maxBytes={MAX_QUERY_BYTES}
      />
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
