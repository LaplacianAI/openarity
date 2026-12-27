/**
 * The team's people: who waits to be let in, then everyone, each with their
 * accounts on the team's channels and when they last spoke on one. For a
 * reader of every conversation, also who else is in the team's chats, and what
 * agents know of each.
 */
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useState } from "react";

import { listPeople } from "@/api";
import { peopleKey, useTeamChannels } from "@/api/channels";
import { nextCursorOf } from "@/api/client";
import {
  CHANNEL_READ,
  MEMORY_READ,
  MEMORY_WRITE,
  READ_ALL,
  usePermissions,
} from "@/api/permissions";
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
import { WhatAgentsKnow, type Whom } from "@/components/what-agents-know";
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
        description="Everyone in the team, those who sign in and those a channel let in, and whoever else is in its chats. A person's accounts are who they are on the team's channels. Agents learn what each does from what is said in a chat, and use it in that chat alone."
      />
      {teamId ? (
        <PeopleBody key={teamId} teamId={teamId} />
      ) : (
        <EmptyState title="No team" body="Join or create a team to see its people." />
      )}
    </div>
  );
}

/** The team's queue and its people, once the permissions say they may be read. */
function PeopleBody({ teamId }: { teamId: string }) {
  const [whom, setWhom] = useState<Whom | null>(null);
  const perms = usePermissions(teamId);
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const set = (next: PeopleSearch) => void navigate({ search: next, replace: true });

  if (perms.isPending) return null;
  if (!perms.can(CHANNEL_READ)) {
    return <ForbiddenState what="the team's people" permission={CHANNEL_READ} />;
  }
  // A link to the bots, opened by someone who is not told of them, is one to everyone.
  const inChats = perms.can(READ_ALL);
  const shown = search.kind === "bot" && !inChats ? { ...search, kind: undefined } : search;
  return (
    <div className="space-y-8">
      <WaitingQueue teamId={teamId} canApprove={perms.can(APPROVE)} />
      <Everyone
        teamId={teamId}
        search={shown}
        onSearch={set}
        inChats={inChats}
        onKnown={inChats && perms.can(MEMORY_READ) ? setWhom : null}
      />
      <WhatAgentsKnow
        teamId={teamId}
        whom={whom}
        canWrite={perms.can(MEMORY_WRITE)}
        onClose={() => setWhom(null)}
      />
    </div>
  );
}

function Everyone({
  teamId,
  search,
  onSearch,
  inChats,
  onKnown,
}: {
  teamId: string;
  search: PeopleSearch;
  onSearch: (next: PeopleSearch) => void;
  /** Whether the reader is told who else is in the team's chats. */
  inChats: boolean;
  /** Opens what agents know of someone; null for a reader who is not told. */
  onKnown: ((w: Whom) => void) | null;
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
      <Filters teamId={teamId} search={search} onSearch={onSearch} bots={inChats} />
      <Settled query={people} what="the team's people" loading="Loading the team's people">
        {(data) => {
          const all = data.pages.flatMap((p) => p.items);
          if (all.length === 0) {
            const bots = search.kind === "bot";
            return filtered ? (
              <EmptyState
                title={bots ? "No bots" : "Nobody matches"}
                body={
                  !bots
                    ? "No one here has that name or email, comes in that way, or is on that channel."
                    : search.q || search.channel
                      ? "No bot here has that name, or is on that channel."
                      : "A bot shows here once it is in one of the team's chats that agents read."
                }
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
                      {onKnown ? <TableHead>What agents know</TableHead> : null}
                      <TableHead>{spokeLabel}</TableHead>
                    </tr>
                  </TableHeader>
                  <TableBody>
                    {all.map((p) => (
                      <PersonRow
                        key={p.user_id ?? p.person_id}
                        person={p}
                        spokeLabel={spokeLabel}
                        onKnown={onKnown}
                      />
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

function PersonRow({
  person: p,
  spokeLabel,
  onKnown,
}: {
  person: Person;
  spokeLabel: string;
  onKnown: ((w: Whom) => void) | null;
}) {
  return (
    <TableRow>
      <TableCell className="md:max-w-0 md:w-1/4 stacked:w-auto stacked:max-w-none">
        <span className="flex items-center gap-1.5">
          <span className="truncate font-medium">{p.name || "No name"}</span>
          {p.bot ? <BotMark /> : null}
        </span>
        <span className="block truncate text-xs text-muted-foreground">{underName(p)}</span>
      </TableCell>
      <TableCell label="Role" className="whitespace-nowrap">
        {p.role ?? <span className="text-muted-foreground">none</span>}
      </TableCell>
      <TableCell label="Accounts">
        {p.accounts.length === 0 ? (
          <span className="text-xs text-muted-foreground">Dashboard only</span>
        ) : (
          <ul className="flex flex-wrap gap-1.5">
            {p.accounts.map((a) => (
              <li key={`${a.channel_id}:${a.sender_ref}`} className="max-w-full">
                <ChannelChip id={a.channel_id} name={a.channel_name} provider={a.provider}>
                  {a.sender_ref ? <Mono className="truncate">{a.sender_ref}</Mono> : null}
                </ChannelChip>
              </li>
            ))}
          </ul>
        )}
      </TableCell>
      {onKnown ? (
        <TableCell label="What agents know" className="md:max-w-0 md:w-1/3 stacked:max-w-none">
          <KnownOf person={p} onOpen={onKnown} />
        </TableCell>
      ) : null}
      <TableCell label={spokeLabel} className="whitespace-nowrap text-muted-foreground">
        {p.last_spoke_at ? <Time iso={p.last_spoke_at} /> : NEVER_SPOKE}
      </TableCell>
    </TableRow>
  );
}

/**
 * The line under a person's name: their email when it is not the name shown,
 * else how they came in. A name with no email is its owner's to choose, so
 * their sign-in id stands under it.
 */
function underName(p: Person): string | null {
  if (!p.user_id) return "Not let in";
  if (p.email) return p.email === p.name ? null : p.email;
  return p.channel_user ? "Let in from a channel" : (p.subject ?? null);
}

/** Another company's bot, told from a person of the same name. */
function BotMark() {
  return (
    <span className="shrink-0 rounded-sm border border-border-strong px-1 text-xs leading-4 text-muted-foreground">
      bot
    </span>
  );
}

/** The newest line agents know of someone, which opens them all. */
function KnownOf({ person: p, onOpen }: { person: Person; onOpen: (w: Whom) => void }) {
  if (!p.known || !p.person_id) {
    return <span className="text-xs text-muted-foreground">In no chat</span>;
  }
  const { total, latest } = p.known;
  const personId = p.person_id;
  return (
    <div className="min-w-0 stacked:text-right">
      <button
        type="button"
        aria-label={`What agents know about ${p.name || "someone with no name"}: ${total > 0 ? latest : "nothing yet"}`}
        onClick={() => onOpen({ personId, name: p.name || "someone with no name" })}
        // The line is thin: on a touch screen the press reaches past it.
        className="group relative rounded-sm text-left focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none pointer-coarse:after:absolute pointer-coarse:after:-inset-3 stacked:text-right"
      >
        <span
          className={cn(
            "line-clamp-2 break-words underline decoration-border-strong underline-offset-4 transition-colors duration-150 group-hover:decoration-current",
            total === 0 && "text-muted-foreground",
          )}
        >
          {total > 0 ? latest : "Nothing yet"}
        </span>
      </button>
      {total > 1 ? (
        <span className="block text-xs text-muted-foreground">and {total - 1} more</span>
      ) : null}
    </div>
  );
}

/** Search by name or email, how someone came in, and a channel they have an account on. */
function Filters({
  teamId,
  search,
  onSearch,
  bots,
}: {
  teamId: string;
  search: PeopleSearch;
  onSearch: (next: PeopleSearch) => void;
  /** Whether the reader is told which bots are in the team's chats. */
  bots: boolean;
}) {
  const channels = useTeamChannels(teamId);
  // The dashboard's channel has no accounts: whoever writes there signs in.
  const withAccounts = (channels.data?.items ?? []).filter((c) => !onlyMembers(c.provider));
  const kinds: { label: string; kind: PersonKind | undefined }[] = [
    { label: "Everyone", kind: undefined },
    { label: "Sign in", kind: "signin" },
    { label: "From a channel", kind: "channel" },
    ...(bots ? [{ label: "Bots", kind: "bot" as const }] : []),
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
