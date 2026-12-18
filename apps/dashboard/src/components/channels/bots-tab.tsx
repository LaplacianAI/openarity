/**
 * A channel's bots: who each speaks for, where it answers and its word,
 * with the agent changed in place and the rest from each row's menu.
 */
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CircleX, KeyRound, LoaderCircle, MoreHorizontal, Pencil, Trash2 } from "lucide-react";
import { useId, useState } from "react";
import { toast } from "sonner";

import { listBots, removeBot, updateBot } from "@/api";
import type { Bot, ListedChannel } from "@/api/types";
import { AgentPicker } from "@/components/agent-picker";
import { answersInWords } from "@/components/answers-in";
import { takenAgents } from "@/components/channels/bot-sheet";
import { Time } from "@/components/facts";
import type { Picked } from "@/components/picker";
import { ErrorState } from "@/components/states";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { SLACK, TELEGRAM, WHATSAPP } from "@/lib/channels";

/** The most pages of bots read for one channel: far past any channel's bots. */
const MAX_PAGES = 20;

/** Every bot of a channel, read page by page: one to a few dozen, all shown. */
export function useBots(teamId: string, channelId: string) {
  return useQuery({
    queryKey: ["bots", teamId, channelId],
    queryFn: async () => {
      const all: Bot[] = [];
      let cursor: string | null = null;
      for (let i = 0; i < MAX_PAGES; i++) {
        const page = await listBots(teamId, channelId, cursor);
        all.push(...page.items);
        if (!page.next_cursor) break;
        cursor = page.next_cursor;
      }
      return all;
    },
  });
}

/** What goes with a removed bot, in its platform's terms. */
function goes(provider: string, name: string): string {
  if (provider === TELEGRAM)
    return `${name} stops answering here, its token is deleted, and Telegram is told to stop posting to it.`;
  if (provider === SLACK)
    return `${name} stops answering here, and its token and signing secret are deleted. Uninstall its Slack app in Slack if no one needs it.`;
  if (provider === WHATSAPP)
    return `${name} stops answering here, and its word calls nothing on this number.`;
  return `${name} stops answering here.`;
}

/** Removing a bot asks first, saying what goes and what stays. */
function RemoveBot({
  teamId,
  bot,
  open,
  onOpenChange,
}: {
  teamId: string;
  bot: Bot;
  open: boolean;
  onOpenChange: (o: boolean) => void;
}) {
  const qc = useQueryClient();
  const remove = useMutation({
    mutationFn: () => removeBot(teamId, bot.channel_id, bot.id),
    onSuccess: () => {
      onOpenChange(false);
      toast.success(`Removed ${bot.name}`);
      void qc.invalidateQueries({ queryKey: ["bots", teamId, bot.channel_id] });
      void qc.invalidateQueries({ queryKey: ["channels", teamId] });
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        onOpenChange(o);
        if (!o) remove.reset();
      }}
    >
      <DialogContent className="sm:max-w-md" role="alertdialog">
        <DialogHeader>
          <DialogTitle>Remove {bot.name}?</DialogTitle>
          <DialogDescription>
            {goes(bot.provider, bot.name)} Its conversations stay readable, and {bot.agent_name} the
            agent is not changed.
          </DialogDescription>
        </DialogHeader>
        {remove.isError ? (
          <p role="alert" className="text-sm text-destructive">
            {remove.error.message}
          </p>
        ) : null}
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            Keep it
          </Button>
          <Button
            type="button"
            variant="destructive"
            loading={remove.isPending}
            onClick={() => remove.mutate()}
          >
            Remove {bot.name}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * The agent a bot speaks for, changed in place: picking one saves it, as
 * nothing else on the row changes with it. While it saves the cell says so;
 * a refusal leaves the bot's own agent and says why under the row.
 */
function AgentCell({
  teamId,
  bot,
  bots,
  canWrite,
  onRefused,
}: {
  teamId: string;
  bot: Bot;
  bots: Bot[];
  canWrite: boolean;
  onRefused: (why: string | null) => void;
}) {
  const id = useId();
  const qc = useQueryClient();
  const save = useMutation({
    mutationFn: (to: Picked) => updateBot(teamId, bot.channel_id, bot.id, { agent_id: to.id }),
    onMutate: () => onRefused(null),
    onSuccess: (b) => {
      toast.success(`${b.name} speaks for ${b.agent_name} now`);
      void qc.invalidateQueries({ queryKey: ["bots", teamId, bot.channel_id] });
      void qc.invalidateQueries({ queryKey: ["channels", teamId] });
    },
    onError: (err: Error, to) =>
      onRefused(
        `${bot.name} still speaks for ${bot.agent_name}: it could not be given ${to.name}. The brain said: ${err.message}`,
      ),
  });
  if (!canWrite) return <span>{bot.agent_name}</span>;
  // While it saves, the pick is shown; once it settles the list is read again.
  const shown: Picked =
    save.isPending && save.variables ? save.variables : { id: bot.agent_id, name: bot.agent_name };
  return (
    <div className="flex items-center gap-2">
      <span id={`${id}-label`} className="sr-only">
        Agent {bot.name} speaks for
      </span>
      <div className="max-w-56">
        <AgentPicker
          teamId={teamId}
          value={shown}
          onChange={(p) => {
            if (p && p.id !== bot.agent_id && !save.isPending) save.mutate(p);
          }}
          exclude={[bot.agent_id]}
          unavailable={takenAgents(bots, bot)}
          field={{ id, labelId: `${id}-label`, quiet: true }}
        />
      </div>
      {save.isPending ? (
        <span
          role="status"
          className="inline-flex items-center gap-1 text-xs text-muted-foreground"
        >
          <LoaderCircle aria-hidden className="size-3 animate-spin text-primary" />
          Saving
        </span>
      ) : null}
    </div>
  );
}

/** A row's actions: edit, a new token, remove; the first bot's remove off, saying why. */
function BotMenu({
  bot,
  onEdit,
  onRemove,
}: {
  bot: Bot;
  onEdit: (bot: Bot, token: boolean) => void;
  onRemove: (bot: Bot) => void;
}) {
  const tokens = bot.provider === SLACK || bot.provider === TELEGRAM;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon-sm" aria-label={`${bot.name}'s actions`}>
          <MoreHorizontal aria-hidden />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-60">
        <DropdownMenuItem onSelect={() => onEdit(bot, false)}>
          <Pencil aria-hidden />
          Edit
        </DropdownMenuItem>
        {tokens ? (
          <DropdownMenuItem onSelect={() => onEdit(bot, true)}>
            <KeyRound aria-hidden />
            Replace its token
          </DropdownMenuItem>
        ) : null}
        <DropdownMenuSeparator />
        <DropdownMenuItem variant="destructive" disabled={bot.first} onSelect={() => onRemove(bot)}>
          <Trash2 aria-hidden />
          Remove
        </DropdownMenuItem>
        {bot.first ? (
          <p className="px-2 pb-2 pl-8 text-xs text-muted-foreground">
            The first bot carries the channel's hook URL and goes only with the channel. Give it
            another agent instead, or disconnect the channel.
          </p>
        ) : null}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function BotsTab({
  teamId,
  channel,
  canWrite,
  onEdit,
}: {
  teamId: string;
  channel: ListedChannel;
  canWrite: boolean;
  /** Opens the sheet on a bot; token opens it on replacing the bot's token. */
  onEdit: (bot: Bot, token: boolean) => void;
}) {
  const bots = useBots(teamId, channel.id);
  const [removing, setRemoving] = useState<Bot | null>(null);
  const [refused, setRefused] = useState<Record<string, string | null>>({});
  const words = channel.provider === WHATSAPP;

  if (bots.isPending) {
    return (
      <div className="space-y-1" role="status" aria-label="Loading bots">
        <Skeleton className="h-10 w-full" />
        <Skeleton className="h-10 w-full" />
      </div>
    );
  }
  if (bots.isError) {
    return (
      <ErrorState
        what={`the bots of ${channel.name}`}
        error={bots.error}
        onRetry={() => bots.refetch()}
        retrying={bots.isRefetching}
      />
    );
  }
  const all = bots.data;
  return (
    <>
      <Table aria-label={`Bots of ${channel.name}`}>
        <TableHeader>
          <tr>
            <TableHead>Bot</TableHead>
            <TableHead>Speaks for</TableHead>
            <TableHead>Answers in</TableHead>
            {words ? <TableHead>Word</TableHead> : null}
            <TableHead>Added</TableHead>
            <TableHead>
              <span className="sr-only">Actions</span>
            </TableHead>
          </tr>
        </TableHeader>
        <TableBody>
          {all.flatMap((b) => {
            const why = refused[b.id];
            const row = (
              <TableRow key={b.id}>
                <TableCell>
                  <span className="font-medium">{b.name}</span>
                  {b.first ? (
                    <span className="ml-2 rounded-full px-2 py-0.5 text-xs text-muted-foreground shadow-[inset_0_0_0_1px_var(--color-rule)]">
                      first
                    </span>
                  ) : null}
                </TableCell>
                <TableCell label="Speaks for">
                  <AgentCell
                    teamId={teamId}
                    bot={b}
                    bots={all}
                    canWrite={canWrite}
                    onRefused={(w) => setRefused((r) => ({ ...r, [b.id]: w }))}
                  />
                </TableCell>
                <TableCell label="Answers in">{answersInWords(b.answers_in)}</TableCell>
                {words ? (
                  <TableCell label="Word">
                    {b.trigger_word ? (
                      <span className="rounded px-1.5 py-0.5 font-mono text-xs shadow-[inset_0_0_0_1px_var(--color-rule)]">
                        {b.trigger_word}
                      </span>
                    ) : (
                      <span className="text-muted-foreground">None: every other message</span>
                    )}
                  </TableCell>
                ) : null}
                <TableCell label="Added" className="whitespace-nowrap text-muted-foreground">
                  <Time iso={b.created_at} />
                </TableCell>
                <TableCell className="text-right stacked:justify-end">
                  {canWrite ? <BotMenu bot={b} onEdit={onEdit} onRemove={setRemoving} /> : null}
                </TableCell>
              </TableRow>
            );
            if (!why) return [row];
            return [
              row,
              <tr key={`${b.id}-refused`}>
                <td colSpan={words ? 6 : 5} className="px-3 pb-3">
                  <p role="alert" className="flex gap-2 rounded-md bg-failed/6 px-3 py-2 text-sm">
                    <CircleX aria-hidden className="mt-0.5 size-4 shrink-0 text-failed" />
                    {why}
                  </p>
                </td>
              </tr>,
            ];
          })}
        </TableBody>
      </Table>
      {removing ? (
        <RemoveBot
          teamId={teamId}
          bot={removing}
          open={removing !== null}
          onOpenChange={(o) => (o ? null : setRemoving(null))}
        />
      ) : null}
    </>
  );
}
