import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useId, useState } from "react";
import { toast } from "sonner";

import { approveSender, listTeamPendingSenders } from "@/api";
import { pendingKey, peopleKey } from "@/api/channels";
import { nextCursorOf } from "@/api/client";
import { useBarredSelf, useTeamMembers } from "@/api/members";
import { CHANNEL_READ, usePermissions } from "@/api/permissions";
import { useCurrentTeam } from "@/api/session";
import { useTeamSummary } from "@/api/summary";
import type { Approval, Member, TeamPendingSender } from "@/api/types";
import { Time } from "@/components/facts";
import { LetIn, MemberOption } from "@/components/let-in";
import { RefreshFailed, Settled } from "@/components/query-state";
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Avatar, EmptyState, LoadMore, Mono, PageHeader } from "@/components/ui-bits";
import { waitedFor } from "@/lib/format";
import { count } from "@/lib/runs";
import { suggestMember } from "@/lib/senders";

type Show = "waiting" | "let-in";

export const Route = createFileRoute("/ui/approvals")({
  // Which list, in the URL so a link can open on who is let in.
  validateSearch: (search: Record<string, unknown>): { show?: Show | undefined } => ({
    show: search.show === "let-in" ? "let-in" : undefined,
  }),
  component: Approvals,
});

// Seeing the queue and acting on it are separate grants. The shipped roles
// hold both or neither; an operator's own role may hold the first alone.
const APPROVE = "sender:approve";

/** "3 people are waiting; the longest, for 2 days." */
function waitingFinding(total: number, oldest: TeamPendingSender | undefined): string {
  if (total === 0 || !oldest) return "No one is waiting.";
  const who =
    total === 1 ? "1 person is waiting" : `${count(total, "person", "people")} are waiting`;
  return total === 1
    ? `${who}, for ${waitedFor(oldest.first_seen)}.`
    : `${who}; the longest, for ${waitedFor(oldest.first_seen)}.`;
}

function Approvals() {
  const { teamId } = useCurrentTeam();
  const show: Show = Route.useSearch().show ?? "waiting";
  const navigate = Route.useNavigate();
  const perms = usePermissions(teamId);
  const canRead = perms.can(CHANNEL_READ);
  const summary = useTeamSummary(teamId);
  const qc = useQueryClient();

  // Every channel's queue in one, the longest waiting first: whoever has
  // waited longest is the one to see to.
  const queue = useInfiniteQuery({
    queryKey: pendingKey(teamId, "team"),
    queryFn: ({ pageParam }) => listTeamPendingSenders(teamId as string, pageParam),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
    enabled: Boolean(teamId) && canRead,
  });
  const rows = queue.data?.pages.flatMap((p) => p.items) ?? [];
  const total = summary.data?.waiting_senders ?? rows.length;

  // Approving binds a sender to a member of this team: the brain accepts no
  // one else. The team's members are readable by every member, where the
  // directory needs user:read, which an approver does not hold.
  const canApprove = perms.can(APPROVE);
  const { read: membersRead, members } = useTeamMembers(teamId, { when: canApprove });
  const self = useBarredSelf(teamId);
  const bindable = members.known === "read" ? members.items : [];

  const approve = useMutation({
    mutationFn: ({ row, as }: { row: TeamPendingSender; as: Approval }) =>
      approveSender(teamId as string, row.channel_id, row.sender_ref, as),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: pendingKey(teamId) });
      void qc.invalidateQueries({ queryKey: ["summary", teamId] });
      // Someone let in is one of the team's people now, or has an account more.
      void qc.invalidateQueries({ queryKey: peopleKey(teamId) });
      toast.success("Sender let in");
    },
    onError: (err: Error) => toast.error(err.message),
  });

  return (
    <div className="space-y-5">
      <PageHeader
        title="Sender approvals"
        finding={canRead && queue.data !== undefined ? waitingFinding(total, rows[0]) : null}
        description="People who wrote in on one of the team's channels and have not been let in. Nothing they send reaches an agent until they are bound to a member, or let in as someone new: a guest of their own, who talks to the agents and changes nothing. There is no reject: someone never let in never reaches an agent."
      />

      {!teamId ? (
        <EmptyState title="No team" body="Join or create a team before reviewing senders." />
      ) : perms.isPending ? null : !canRead ? (
        <ForbiddenState what="who is waiting" permission={CHANNEL_READ} />
      ) : (
        <Tabs
          value={show}
          onValueChange={(v) =>
            navigate({ search: { show: v === "let-in" ? "let-in" : undefined }, replace: true })
          }
          className="gap-4"
        >
          <TabsList>
            <TabsTrigger value="waiting">Waiting</TabsTrigger>
            <TabsTrigger value="let-in">Let in</TabsTrigger>
          </TabsList>
          <TabsContent value="waiting">{waitingList()}</TabsContent>
          <TabsContent value="let-in">
            <LetIn
              teamId={teamId}
              canRemove={canApprove}
              canManage={perms.can("membership:write")}
            />
          </TabsContent>
        </Tabs>
      )}
    </div>
  );

  function waitingList() {
    // A failed refresh keeps the rows, and says so; only a read never had waits.
    return (
      <div className="space-y-3">
        <Settled query={queue} what="who is waiting" loading="Loading who is waiting">
          {() =>
            rows.length === 0 ? (
              <EmptyState
                title="No one is waiting"
                body="Someone who writes in on one of the team's channels before being let in appears here, the longest waiting first."
              />
            ) : (
              <>
                {canApprove ? (
                  <RefreshFailed
                    query={membersRead}
                    what="the team's members, whom a sender is let in as"
                  />
                ) : null}
                <Table
                  stack="lg"
                  aria-label="Senders waiting to be let in, the longest waiting first"
                >
                  <TableHeader>
                    <tr>
                      <TableHead>Sender</TableHead>
                      <TableHead>Channel</TableHead>
                      <TableHead>Waiting</TableHead>
                      <TableHead numeric>Messages</TableHead>
                      <TableHead>Last seen</TableHead>
                      {canApprove ? (
                        <TableHead>
                          <span className="sr-only">Let in</span>
                        </TableHead>
                      ) : null}
                    </tr>
                  </TableHeader>
                  <TableBody>
                    {rows.map((row) => (
                      <TableRow
                        key={`${row.channel_id}/${row.sender_ref}`}
                        data-sender={row.sender_ref}
                      >
                        <TableCell>
                          <span className="flex min-w-0 items-center gap-2.5">
                            <Avatar name={row.sender_name || row.sender_ref} />
                            <span className="min-w-0">
                              {/* A name the stranger typed: text, never markup. */}
                              <span className="block truncate font-medium">
                                {row.sender_name || row.sender_ref}
                              </span>
                              {row.sender_name ? (
                                <Mono className="block truncate">{row.sender_ref}</Mono>
                              ) : null}
                            </span>
                          </span>
                        </TableCell>
                        <TableCell label="Channel" className="text-muted-foreground">
                          {row.channel_name} · {row.channel_provider}
                        </TableCell>
                        <TableCell label="Waiting" className="whitespace-nowrap">
                          {waitedFor(row.first_seen)}
                        </TableCell>
                        <TableCell label="Messages" numeric>
                          {row.seen_count.toLocaleString("en-US")}
                        </TableCell>
                        <TableCell
                          label="Last seen"
                          className="whitespace-nowrap text-muted-foreground"
                        >
                          <Time iso={row.last_seen} />
                        </TableCell>
                        {canApprove ? (
                          <TableCell>
                            <BindTo
                              disabled={approve.isPending || members.known === "reading"}
                              members={bindable}
                              self={self}
                              suggested={suggestMember(row.sender_name, bindable)}
                              onApprove={(as) => approve.mutate({ row, as })}
                            />
                          </TableCell>
                        ) : null}
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
                <LoadMore
                  hasMore={Boolean(queue.hasNextPage)}
                  loading={queue.isFetchingNextPage}
                  onClick={() => queue.fetchNextPage()}
                  loadedLabel={`${rows.length} sender${rows.length === 1 ? "" : "s"} loaded`}
                />
              </>
            )
          }
        </Settled>
      </div>
    );
  }
}

/** The choice that lets a sender in as someone new, a guest of their own. */
const SOMEONE_NEW = "someone-new";

/**
 * Who a sender is, then Approve. A member whose name fits the sender's is
 * listed first and marked, never chosen: the name is the stranger's to pick,
 * and a pre-chosen match would let them steer whom they are bound to. Approve
 * with no one chosen says so rather than sitting greyed out. Someone new is a
 * guest named as they named themselves; their role is changed under Let in.
 */
function BindTo({
  members,
  self,
  suggested,
  disabled,
  onApprove,
}: {
  members: Member[];
  /** The reader, when they may not let a sender in as themselves; else null. */
  self: string | null;
  suggested: string | null;
  disabled: boolean;
  onApprove: (as: Approval) => void;
}) {
  const [picked, setPicked] = useState<string>("");
  const [asked, setAsked] = useState(false);
  const userId = picked;
  const listed = suggested
    ? [
        ...members.filter((m) => m.user_id === suggested),
        ...members.filter((m) => m.user_id !== suggested),
      ]
    : members;
  const noteId = useId();

  return (
    <div className="flex flex-wrap items-center justify-end gap-1.5 stacked:justify-start">
      <Select value={userId} onValueChange={setPicked}>
        <SelectTrigger
          className="h-8 w-64 text-xs stacked:h-10 stacked:w-full"
          aria-label="Bind this sender to"
          aria-describedby={asked && !userId ? noteId : undefined}
        >
          <SelectValue placeholder="Bind to a member…" />
        </SelectTrigger>
        <SelectContent className="max-w-(--radix-select-content-available-width)">
          <SelectItem value={SOMEONE_NEW}>Someone new, as a guest</SelectItem>
          {listed.map((m) => (
            <MemberOption
              key={m.user_id}
              member={m}
              barred={m.user_id === self}
              matches={m.user_id === suggested}
            />
          ))}
        </SelectContent>
      </Select>
      <Button
        variant="outline"
        size="sm"
        className="stacked:h-10"
        disabled={disabled}
        onClick={() =>
          userId === SOMEONE_NEW
            ? onApprove({ new: { role: "guest" } })
            : userId
              ? onApprove({ user_id: userId })
              : setAsked(true)
        }
      >
        Approve
      </Button>
      {asked && !userId ? (
        <p
          id={noteId}
          role="alert"
          className="basis-full text-right text-xs text-failed stacked:text-left"
        >
          Choose which member they are, or someone new, first.
        </p>
      ) : null}
    </div>
  );
}
