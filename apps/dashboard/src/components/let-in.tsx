import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { toast } from "sonner";

import {
  approveSender,
  listApprovedSenders,
  listChannels,
  removeSender,
  updateMember,
} from "@/api";
import { pendingKey, peopleKey } from "@/api/channels";
import { nextCursorOf } from "@/api/client";
import { type Members, useBarredSelf, useTeamMembers } from "@/api/members";
import type { ApprovedSender, ListedChannel, Member } from "@/api/types";
import { Time } from "@/components/facts";
import { RefreshFailed, Settled } from "@/components/query-state";
import { Field } from "@/components/registry-bits";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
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
import { EmptyState, LoadMore, Mono } from "@/components/ui-bits";
import { memberAccount } from "@/lib/members";
import { NEVER_SPOKE } from "@/lib/people";
import { ROLES } from "@/lib/roles";

/**
 * Who has been let in, channel by channel, as whom, and the way to change
 * that or stop letting someone in. The brain keeps the list per channel, so
 * each is read alone. Moving a sender is sender:approve, like letting them in;
 * a role or a channel user's name is membership:write.
 */
export function LetIn({
  teamId,
  canRemove,
  canManage = false,
}: {
  teamId: string;
  canRemove: boolean;
  canManage?: boolean;
}) {
  // Who each sender is bound to is known whether or not the reader may approve.
  const { read: membersRead, members } = useTeamMembers(teamId);
  const channels = useQuery({
    queryKey: ["channels", teamId, "let-in"],
    queryFn: () => listChannels(teamId),
  });

  return (
    <div className="space-y-8">
      <Settled query={channels} what="the team's channels" loading="Loading channels" rows={1}>
        {(data) =>
          data.items.length === 0 ? (
            <EmptyState
              title="No channels yet"
              body="Someone is let in on a channel, so with none there is no one to list."
            />
          ) : (
            <>
              <RefreshFailed query={membersRead} what="the team's members, who senders speak as" />
              {data.items.map((c) => (
                <OnChannel
                  key={c.id}
                  teamId={teamId}
                  channel={c}
                  members={members}
                  canRemove={canRemove}
                  canManage={canManage}
                />
              ))}
            </>
          )
        }
      </Settled>
    </div>
  );
}

/**
 * Whom a sender speaks as: what the list and the edit dialog both say. A member
 * by their account, as their name is theirs to choose, in the team still or
 * not; someone let in as themselves by the name an admin gave them.
 */
function speaksAs(s: ApprovedSender): string {
  if (!s.subject) return s.name || "No name given";
  return memberAccount({ name: s.name, email: s.email ?? undefined, subject: s.subject });
}

/** Who is let in on one channel, as whom, with the way to change that or stop it. */
export function OnChannel({
  teamId,
  channel,
  members,
  canRemove,
  canManage,
  heading = true,
}: {
  teamId: string;
  channel: ListedChannel;
  /** The team's members, as far as they are known. */
  members: Members;
  canRemove: boolean;
  canManage: boolean;
  /** Whether to head the list with the channel's name: not on the channel's own page. */
  heading?: boolean;
}) {
  const [removing, setRemoving] = useState<ApprovedSender | null>(null);
  const [editing, setEditing] = useState<ApprovedSender | null>(null);
  const senders = useInfiniteQuery({
    queryKey: ["approved", teamId, channel.id],
    queryFn: ({ pageParam }) => listApprovedSenders(teamId, channel.id, pageParam),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
  });
  const id = `let-in-${channel.id}`;

  return (
    <section aria-labelledby={id} className="space-y-3">
      <h2 id={id} className={heading ? "text-base font-medium" : "sr-only"}>
        {heading ? channel.name : `Let in on ${channel.name}`}
      </h2>
      <Settled
        query={senders}
        what={`who is let in on ${channel.name}`}
        loading={`Loading who is let in on ${channel.name}`}
        rows={1}
      >
        {(data) => {
          const all = data.pages.flatMap((p) => p.items);
          return all.length === 0 ? (
            <p className="text-sm text-muted-foreground">No one has been let in on this channel.</p>
          ) : (
            <div>
              <Table aria-label={`Let in on ${channel.name}`}>
                <TableHeader>
                  <tr>
                    <TableHead>Sender</TableHead>
                    <TableHead>Speaks as</TableHead>
                    <TableHead>Role</TableHead>
                    <TableHead>Let in</TableHead>
                    <TableHead>Last spoke</TableHead>
                    {canRemove ? (
                      <TableHead>
                        <span className="sr-only">Edit or remove</span>
                      </TableHead>
                    ) : null}
                  </tr>
                </TableHeader>
                <TableBody>
                  {all.map((s) => (
                    <TableRow key={s.sender_ref} data-sender={s.sender_ref}>
                      <TableCell>
                        <Mono className="block truncate">{s.sender_ref}</Mono>
                      </TableCell>
                      <TableCell label="Speaks as">
                        {speaksAs(s)}
                        {s.channel_user ? (
                          <span className="ml-1.5 text-xs text-muted-foreground">their own</span>
                        ) : null}
                      </TableCell>
                      <TableCell label="Role" className="whitespace-nowrap">
                        {s.role || <span className="text-muted-foreground">not in the team</span>}
                      </TableCell>
                      <TableCell label="Let in" className="whitespace-nowrap text-muted-foreground">
                        <Time iso={s.created_at} />
                      </TableCell>
                      <TableCell
                        label="Last spoke"
                        className="whitespace-nowrap text-muted-foreground"
                      >
                        {s.last_spoke_at ? <Time iso={s.last_spoke_at} /> : NEVER_SPOKE}
                      </TableCell>
                      {canRemove ? (
                        <TableCell className="text-right stacked:justify-end">
                          <Button
                            variant="ghost"
                            size="sm"
                            aria-label={`Edit ${s.sender_ref}`}
                            onClick={() => setEditing(s)}
                          >
                            Edit
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            aria-label={`Remove ${s.sender_ref}`}
                            onClick={() => setRemoving(s)}
                          >
                            Remove
                          </Button>
                        </TableCell>
                      ) : null}
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              <LoadMore
                hasMore={Boolean(senders.hasNextPage)}
                loading={senders.isFetchingNextPage}
                onClick={() => senders.fetchNextPage()}
                loadedLabel={`${all.length} let in`}
              />
            </div>
          );
        }}
      </Settled>
      {canRemove ? (
        <>
          <RemoveSender
            teamId={teamId}
            channel={channel}
            sender={removing}
            onClose={() => setRemoving(null)}
          />
          <EditSender
            key={editing?.sender_ref ?? "none"}
            teamId={teamId}
            channel={channel}
            sender={editing}
            members={members}
            canManage={canManage}
            onClose={() => setEditing(null)}
          />
        </>
      ) : null}
    </section>
  );
}

function RemoveSender({
  teamId,
  channel,
  sender,
  onClose,
}: {
  teamId: string;
  channel: ListedChannel;
  sender: ApprovedSender | null;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const remove = useMutation({
    mutationFn: (s: ApprovedSender) => removeSender(teamId, channel.id, s.sender_ref),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["approved", teamId, channel.id] });
      void qc.invalidateQueries({ queryKey: peopleKey(teamId) });
      // Whoever writes again waits once more: the queues are read again too.
      void qc.invalidateQueries({ queryKey: pendingKey(teamId) });
      toast.success(`No longer let in on ${channel.name}`);
      close();
    },
  });
  const close = () => {
    remove.reset();
    onClose();
  };

  return (
    <Dialog open={sender !== null} onOpenChange={(o) => (o ? null : close())}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            Stop letting {sender?.sender_ref} in on {channel.name}?
          </DialogTitle>
          <DialogDescription>
            What they send stops reaching the team's agents. If they write again, they wait in
            Approvals to be let in.
          </DialogDescription>
        </DialogHeader>
        {remove.isError ? (
          <p role="alert" className="text-sm text-destructive">
            {remove.error.message}
          </p>
        ) : null}
        <DialogFooter>
          <Button type="button" variant="outline" onClick={close}>
            Keep them
          </Button>
          <Button
            type="button"
            variant="destructive"
            loading={remove.isPending}
            onClick={() => (sender ? remove.mutate(sender) : null)}
          >
            Remove
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Who the sender speaks as when that is a user of their own. */
const THEIR_OWN = "their-own";

/**
 * Editing an approval: moving the sender to another member, as approving
 * again does, or changing the role and name of the user they speak as, in
 * place. Moving a sender off a user of their own deletes that user, and the
 * sheet says so before it saves.
 */
function EditSender({
  teamId,
  channel,
  sender,
  members,
  canManage,
  onClose,
}: {
  teamId: string;
  channel: ListedChannel;
  sender: ApprovedSender | null;
  members: Members;
  canManage: boolean;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const current = sender?.channel_user ? THEIR_OWN : (sender?.user_id ?? "");
  const [speaksAsNow, setSpeaksAs] = useState(current);
  const [role, setRole] = useState(sender?.role ?? "");
  const [name, setName] = useState(sender?.name ?? "");
  const moving = speaksAsNow !== current;
  const self = useBarredSelf(teamId);
  const people = members.known === "read" ? members.items.filter((m) => !m.channel_user) : [];
  // Whom they speak as now is always offered, by name, even when the list
  // doesn't hold them (not read, or gone), so the choice is never blank.
  const listedNow =
    sender !== null && !sender.channel_user && people.some((m) => m.user_id === current);
  // Why the members can't be chosen from yet, if they can't: then whom
  // they speak as can't be changed here, and the dialog says so.
  const held =
    members.known === "reading"
      ? "The team's members are still being read; whom they speak as can be changed once they are."
      : members.known === "read"
        ? null
        : members.known === "off"
          ? "The team's members aren't read here, so whom they speak as can't be changed here."
          : "The team's members couldn't be read, so they can't be moved to someone else here.";
  const noteId = useId();

  const save = useMutation({
    mutationFn: async (s: ApprovedSender) => {
      if (moving) {
        await approveSender(teamId, channel.id, s.sender_ref, { user_id: speaksAsNow });
        return;
      }
      const change: { role?: string; name?: string } = {};
      if (role && role !== s.role) change.role = role;
      if (s.channel_user && name.trim() && name.trim() !== s.name) change.name = name.trim();
      if (change.role || change.name) await updateMember(teamId, s.user_id, change);
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["approved", teamId, channel.id] });
      void qc.invalidateQueries({ queryKey: ["members", teamId] });
      void qc.invalidateQueries({ queryKey: peopleKey(teamId) });
      toast.success("Saved");
      onClose();
    },
  });

  return (
    <Dialog open={sender !== null} onOpenChange={(o) => (o ? null : onClose())}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            Edit {sender?.sender_ref} on {channel.name}
          </DialogTitle>
          <DialogDescription>
            Who their messages are from, and what that person may do in the team.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <Field label="Speaks as" htmlFor="edit-speaks-as">
            <Select value={speaksAsNow} onValueChange={setSpeaksAs} disabled={held !== null}>
              <SelectTrigger
                id="edit-speaks-as"
                aria-label="Speaks as"
                aria-describedby={held ? noteId : undefined}
                className="w-full"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent className="max-w-(--radix-select-content-available-width)">
                {sender?.channel_user ? (
                  <SelectItem value={THEIR_OWN}>Their own: {sender.name}</SelectItem>
                ) : null}
                {sender && !sender.channel_user && !listedNow ? (
                  <SelectItem value={current}>{speaksAs(sender)}</SelectItem>
                ) : null}
                {people.map((m) => (
                  <MemberOption
                    key={m.user_id}
                    member={m}
                    // Already theirs stays a choice.
                    barred={m.user_id === self && m.user_id !== current}
                  />
                ))}
              </SelectContent>
            </Select>
          </Field>
          {held ? (
            <p id={noteId} className="text-sm text-muted-foreground">
              {held}
            </p>
          ) : null}
          {moving && sender?.channel_user ? (
            <p role="alert" className="text-sm text-failed">
              {sender.name}'s own identity is deleted, with anything they own.
            </p>
          ) : null}
          {canManage && !moving ? (
            <>
              <Field label="Role" htmlFor="edit-role">
                <Select value={role} onValueChange={setRole}>
                  <SelectTrigger id="edit-role" aria-label="Role" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {ROLES.map((r) => (
                      <SelectItem key={r} value={r}>
                        {r}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
              {sender?.channel_user ? (
                <Field label="Name" htmlFor="edit-name">
                  <Input
                    id="edit-name"
                    value={name}
                    maxLength={64}
                    onChange={(e) => setName(e.target.value)}
                  />
                </Field>
              ) : null}
            </>
          ) : null}
        </div>
        {save.isError ? (
          <p role="alert" className="text-sm text-destructive">
            {save.error.message}
          </p>
        ) : null}
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button
            type="button"
            loading={save.isPending}
            onClick={() => (sender ? save.mutate(sender) : null)}
          >
            Save
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * A member a sender can be let in as. barred is the reader, when that is not
 * theirs to do: it stays listed, saying who can, rather than fail when saved.
 */
export function MemberOption({
  member,
  barred,
  matches = false,
}: {
  member: Member;
  barred: boolean;
  /** The sender goes by their name. */
  matches?: boolean;
}) {
  return (
    <SelectItem value={member.user_id} disabled={barred}>
      <span className="min-w-0 wrap-anywhere">
        {memberAccount(member)}
        {matches ? " (matches their name)" : ""}
        {barred ? " (you: ask an admin)" : ""}
      </span>
    </SelectItem>
  );
}
