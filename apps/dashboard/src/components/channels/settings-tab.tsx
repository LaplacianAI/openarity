/**
 * What is a channel's own, rather than a bot's: where its webhooks go, its
 * number, whether strangers are told they wait, how replies show their work,
 * where a custom channel's replies go, and disconnecting it.
 */
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { toast } from "sonner";

import { deleteChannel, updateChannel } from "@/api";
import type { ListedChannel, ReplyMode } from "@/api/types";
import { AnsweredBy } from "@/components/channel-agent";
import { KeyValue, KeyValues } from "@/components/facts";
import { LinkNumber } from "@/components/link-number";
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
import { Mono } from "@/components/ui-bits";
import { channelNameRule, DASHBOARD, hasBots, hookAddress, SLACK, TELEGRAM } from "@/lib/channels";

const WRITE = "channel:write";

/** A channel's settings, each changed in place by someone with channel:write. */
export function SettingsTab({
  teamId,
  channel,
  canWrite,
  onChanged,
  onDeleted,
}: {
  teamId: string;
  channel: ListedChannel;
  canWrite: boolean;
  onChanged: () => void;
  onDeleted: () => void;
}) {
  const builtIn = channel.provider === DASHBOARD;
  const bots = hasBots(channel.provider);
  return (
    <div className="space-y-6">
      <KeyValues>
        {builtIn ? null : (
          <KeyValue label="Name">
            {channel.name}
            {canWrite ? <Rename teamId={teamId} channel={channel} onChanged={onChanged} /> : null}
          </KeyValue>
        )}
        {builtIn ? (
          <KeyValue label="Answered by">The agent each conversation was started with.</KeyValue>
        ) : bots ? null : (
          <KeyValue label="Answered by">
            <AnsweredBy
              teamId={teamId}
              channel={channel}
              canWrite={canWrite}
              onChanged={onChanged}
            />
            <p className="mt-1 text-xs text-muted-foreground">
              A message can name another agent of the team; this one answers the rest.
            </p>
          </KeyValue>
        )}
        {builtIn ? (
          <KeyValue label="Messages">
            Typed here, on the dashboard: asking the team starts a conversation on this channel, and
            the answer is read in the conversation as it is written.
          </KeyValue>
        ) : channel.can_pair ? (
          <KeyValue label="Number">
            {canWrite ? (
              <LinkNumber
                teamId={teamId}
                channelId={channel.id}
                word={channel.trigger_word ?? ""}
              />
            ) : (
              <>Linked by pairing a phone, which needs {WRITE}.</>
            )}
          </KeyValue>
        ) : bots ? null : (
          <>
            <KeyValue label={channel.hook_url ? "Webhook URL" : "Webhook path"}>
              <Mono className="break-all text-foreground">POST {hookAddress(channel)}</Mono>
            </KeyValue>
            <KeyValue label="Signing secret">
              In the secret store. It was shown once, when the channel was connected.
            </KeyValue>
          </>
        )}
        {channel.provider === TELEGRAM && channel.can_reply ? (
          <KeyValue label="Replies to">
            Back into the Telegram chat each message came from.
          </KeyValue>
        ) : null}
        {channel.provider === SLACK && channel.can_reply ? (
          <KeyValue label="Replies to">
            A direct message in place, and a channel in a thread under the message that asked.
          </KeyValue>
        ) : null}
        {channel.can_notify ? (
          <KeyValue label="Waiting senders">
            {channel.notify_strangers
              ? "Told once that they are waiting, and again when let in."
              : "Not told anything. Their messages wait in Sender approvals."}
            {canWrite ? (
              <NotifyStrangers teamId={teamId} channel={channel} onChanged={onChanged} />
            ) : null}
          </KeyValue>
        ) : null}
        {channel.can_show_events ? (
          <KeyValue label="While it works">
            {channel.reply_mode === "events"
              ? "Each step is sent as it happens: the tools it uses, the agents it asks. Every message stays in the chat; the answer comes last."
              : "Nothing until the answer, which is sent alone."}
            {canWrite ? (
              <EditReplyMode teamId={teamId} channel={channel} onChanged={onChanged} />
            ) : null}
          </KeyValue>
        ) : null}
        {channel.takes_reply_url ? (
          <KeyValue label="Replies to">
            {channel.reply_url ? (
              <Mono className="break-all text-foreground">{channel.reply_url}</Mono>
            ) : (
              "Not set, so the team's replies are not sent."
            )}
            {canWrite ? (
              <EditReplyURL teamId={teamId} channel={channel} onChanged={onChanged} />
            ) : null}
          </KeyValue>
        ) : null}
      </KeyValues>

      <div className="flex flex-wrap items-center gap-3 border-t border-rule pt-4">
        {builtIn ? (
          <p className="text-sm text-muted-foreground">
            Built in: every team has this channel, so it cannot be disconnected.
          </p>
        ) : (
          <>
            <div className="min-w-0 flex-1">
              <p className="text-sm font-medium">Disconnect {channel.name}</p>
              <p className="text-xs text-muted-foreground">
                {bots
                  ? "Removes its bots and their tokens, and tells each platform to stop posting. Its chats stay readable."
                  : "Its signing secret goes with it, and its webhooks stop being accepted. Its chats stay readable."}
              </p>
            </div>
            {canWrite ? (
              <DeleteChannel teamId={teamId} channel={channel} onDeleted={onDeleted} />
            ) : (
              <p className="text-xs text-muted-foreground">Disconnecting needs {WRITE}.</p>
            )}
          </>
        )}
      </div>
    </div>
  );
}

/**
 * Whether a sender nobody has let in is told so. Off, they hear nothing, as
 * before; on, the bot says once that they are waiting and again when they are
 * in, so they know to send their message again.
 */
function NotifyStrangers({
  teamId,
  channel,
  onChanged,
}: {
  teamId: string;
  channel: ListedChannel;
  onChanged: () => void;
}) {
  const on = channel.notify_strangers === true;
  const save = useMutation({
    mutationFn: (next: boolean) => updateChannel(teamId, channel.id, { notify_strangers: next }),
    onSuccess: (c) => {
      toast.success(
        c.notify_strangers
          ? `${channel.name} tells senders they are waiting`
          : `${channel.name} no longer tells senders they are waiting`,
      );
      onChanged();
    },
  });

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="mt-2 block"
        loading={save.isPending}
        onClick={() => save.mutate(!on)}
      >
        {on ? "Stop telling them" : "Tell them"}
      </Button>
      {save.isError ? (
        <p role="alert" className="mt-1 text-sm text-destructive">
          {save.error.message}
        </p>
      ) : null}
    </>
  );
}

/**
 * A new name for the channel, unique in the team. Its bots, chats, people and
 * hook URLs stay as they are, so it asks nothing first.
 */
function Rename({
  teamId,
  channel,
  onChanged,
}: {
  teamId: string;
  channel: ListedChannel;
  onChanged: () => void;
}) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const [name, setName] = useState(channel.name);
  const save = useMutation({
    mutationFn: (next: string) => updateChannel(teamId, channel.id, { name: next }),
    onSuccess: (c) => {
      setOpen(false);
      toast.success(`Renamed to ${c.name}`);
      onChanged();
      // People's accounts name their channel.
      void qc.invalidateQueries({ queryKey: ["people", teamId] });
    },
  });
  const typed = name.trim();
  const problem = channelNameRule(name);
  // Said once something is typed: an empty box on opening is not a mistake yet.
  const shown = typed === channel.name ? null : problem;

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="mt-2 block"
        onClick={() => {
          setName(channel.name);
          save.reset();
          setOpen(true);
        }}
      >
        Rename
      </Button>
      <Dialog open={open} onOpenChange={(o) => (save.isPending ? null : setOpen(o))}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Rename {channel.name}</DialogTitle>
            <DialogDescription>
              No other channel of the team may have the name. Its bots, chats, people and webhook
              addresses stay as they are.
            </DialogDescription>
          </DialogHeader>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (!problem && typed !== channel.name && !save.isPending) save.mutate(typed);
            }}
            className="space-y-3"
          >
            <Field label="Name" htmlFor="channel-name" error={shown}>
              <Input
                id="channel-name"
                value={name}
                autoComplete="off"
                onChange={(e) => {
                  setName(e.target.value);
                  if (save.isError) save.reset();
                }}
              />
            </Field>
            {save.isError ? (
              <p role="alert" className="text-sm text-destructive">
                {save.error.message}
              </p>
            ) : null}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={save.isPending}
                onClick={() => setOpen(false)}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                disabled={Boolean(problem) || typed === channel.name}
                loading={save.isPending}
              >
                Rename
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}

/**
 * Whether a run's steps are sent to the conversation before its answer. Each
 * is a message that stays, so the switch says which it will be.
 */
function EditReplyMode({
  teamId,
  channel,
  onChanged,
}: {
  teamId: string;
  channel: ListedChannel;
  onChanged: () => void;
}) {
  const events = channel.reply_mode === "events";
  const save = useMutation({
    mutationFn: (next: ReplyMode) => updateChannel(teamId, channel.id, { reply_mode: next }),
    onSuccess: (c) => {
      toast.success(
        c.reply_mode === "events"
          ? `${channel.name} sends each step, then the answer`
          : `${channel.name} sends the answer alone`,
      );
      onChanged();
    },
  });

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="mt-2 block"
        loading={save.isPending}
        onClick={() => save.mutate(events ? "final" : "events")}
      >
        {events ? "Send the answer alone" : "Send each step"}
      </Button>
      {save.isError ? (
        <p role="alert" className="mt-1 text-sm text-destructive">
          {save.error.message}
        </p>
      ) : null}
    </>
  );
}

/**
 * Where the channel's replies go, set or stopped. Stopping gives up any reply
 * still waiting, so it says so before it is done.
 */
function EditReplyURL({
  teamId,
  channel,
  onChanged,
}: {
  teamId: string;
  channel: ListedChannel;
  onChanged: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [url, setURL] = useState(channel.reply_url ?? "");
  const save = useMutation({
    mutationFn: (replyURL: string | null) =>
      updateChannel(teamId, channel.id, { reply_url: replyURL }),
    onSuccess: (c) => {
      setOpen(false);
      toast.success(
        c.reply_url
          ? `Replies from ${channel.name} go to ${c.reply_url}`
          : `Replies from ${channel.name} stopped`,
      );
      onChanged();
    },
  });
  // A url input drops the whitespace around what is typed or pasted, so the
  // value is already what the brain is sent.
  const typed = url;

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="mt-2 block"
        onClick={() => {
          setURL(channel.reply_url ?? "");
          save.reset();
          setOpen(true);
        }}
      >
        {channel.reply_url ? "Change where replies go" : "Set where replies go"}
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>Replies from {channel.name}</DialogTitle>
            <DialogDescription>
              The team's answers are posted here, signed with the channel's secret. An address with
              a query, a fragment or credentials in it is refused: everyone in the team can read it,
              and the signature is what proves a reply is real. Stopping replies gives up any reply
              still waiting to be sent.
            </DialogDescription>
          </DialogHeader>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (typed) save.mutate(typed);
            }}
            className="space-y-3"
          >
            <Field label="Reply URL" htmlFor="reply-url" hint="http or https.">
              <Input
                id="reply-url"
                type="url"
                value={url}
                placeholder="https://support.example.com/openarity/replies"
                onChange={(e) => setURL(e.target.value)}
              />
            </Field>
            {save.isError ? (
              <p role="alert" className="text-sm text-destructive">
                {save.error.message}
              </p>
            ) : null}
            <DialogFooter className="gap-2 sm:justify-between">
              {channel.reply_url ? (
                <Button
                  type="button"
                  variant="outline"
                  className="text-destructive"
                  loading={save.isPending && save.variables === null}
                  onClick={() => save.mutate(null)}
                >
                  Stop replies
                </Button>
              ) : (
                <span />
              )}
              <div className="flex gap-2">
                <Button type="button" variant="outline" onClick={() => setOpen(false)}>
                  Cancel
                </Button>
                <Button
                  type="submit"
                  disabled={!typed}
                  loading={save.isPending && save.variables !== null}
                >
                  Save
                </Button>
              </div>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}

/** Disconnecting asks first: the signing secret goes with the channel. */
function DeleteChannel({
  teamId,
  channel,
  onDeleted,
}: {
  teamId: string;
  channel: ListedChannel;
  onDeleted: () => void;
}) {
  const [open, setOpen] = useState(false);
  const remove = useMutation({
    mutationFn: () => deleteChannel(teamId, channel.id),
    onSuccess: () => {
      setOpen(false);
      toast.success(`Disconnected ${channel.name}`);
      onDeleted();
    },
  });

  return (
    <>
      <Button variant="outline" className="text-destructive" onClick={() => setOpen(true)}>
        Disconnect
      </Button>
      <Dialog
        open={open}
        onOpenChange={(o) => {
          setOpen(o);
          if (!o) remove.reset();
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Disconnect {channel.name}?</DialogTitle>
            <DialogDescription>
              Its bots and secrets are deleted with it, and the platform's webhooks stop being
              accepted. Its chats stay readable. Connecting it again means new addresses and new
              secrets.
            </DialogDescription>
          </DialogHeader>
          {remove.isError ? (
            <p role="alert" className="text-sm text-destructive">
              {remove.error.message}
            </p>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setOpen(false)}>
              Keep it
            </Button>
            <Button
              type="button"
              variant="destructive"
              loading={remove.isPending}
              onClick={() => remove.mutate()}
            >
              Disconnect
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
