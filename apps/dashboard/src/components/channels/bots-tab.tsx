/**
 * A channel's bots: who each speaks for, where it answers and its word,
 * with the agent changed in place and the rest from each row's menu.
 */
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  CircleX,
  KeyRound,
  LoaderCircle,
  MoreHorizontal,
  Pencil,
  Plus,
  Trash2,
} from "lucide-react";
import { useId, useState } from "react";
import { toast } from "sonner";

import { removeBot, updateBot } from "@/api";
import { botsKey, type Every, useBots } from "@/api/channels";
import type { Bot, ListedChannel } from "@/api/types";
import { AgentPicker } from "@/components/agent-picker";
import { answersInWords } from "@/components/answers-in";
import { takenAgents } from "@/components/channels/bot-sheet";
import { Time } from "@/components/facts";
import type { Picked } from "@/components/picker";
import { Settled } from "@/components/query-state";
import { EmptyState } from "@/components/states";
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  hasGroups,
  hasTokens,
  hasWords,
  SLACK,
  saidAloud,
  TELEGRAM,
  WHATSAPP,
} from "@/lib/channels";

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
  // However it closes, a refusal said in it goes, so it opens again clean.
  const close = () => {
    onOpenChange(false);
    remove.reset();
  };
  const remove = useMutation({
    mutationFn: () => removeBot(teamId, bot.channel_id, bot.id),
    onSuccess: () => {
      close();
      toast.success(`Removed ${bot.name}`);
    },
    // Refused or not, the list is read again: a bot already gone leaves it.
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: botsKey(teamId, bot.channel_id) });
      void qc.invalidateQueries({ queryKey: ["channels", teamId] });
    },
  });
  return (
    <Dialog open={open} onOpenChange={(o) => (o ? onOpenChange(true) : close())}>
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
          <Button type="button" variant="outline" onClick={close}>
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
      // The row shows its new agent at once, not the old one until the list
      // is read again; only the bot's own fields go in the cache, never a secret.
      const { connected: _c, warnings: _w, signing_secret: _s, ...row } = b;
      qc.setQueryData<Every<Bot>>(botsKey(teamId, bot.channel_id), (old) =>
        old ? { ...old, items: old.items.map((x) => (x.id === row.id ? row : x)) } : old,
      );
      void qc.invalidateQueries({ queryKey: botsKey(teamId, bot.channel_id) });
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
  const tokens = hasTokens(bot.provider);
  const whyId = useId();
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
        <DropdownMenuItem
          variant="destructive"
          disabled={bot.first}
          aria-describedby={bot.first ? whyId : undefined}
          onSelect={() => onRemove(bot)}
        >
          <Trash2 aria-hidden />
          Remove
        </DropdownMenuItem>
        {bot.first ? (
          <p id={whyId} className="px-2 pb-2 pl-8 text-xs text-muted-foreground">
            The first bot carries the channel's hook URL and goes only with the channel. Give it
            another agent instead, or disconnect the channel.
          </p>
        ) : null}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** The column of what calls each bot. */
function wordHead(provider: string): string {
  return saidAloud(provider) ? "Called" : "Word";
}

/** One bot's row, and under it why its agent could not be changed, when it could not. */
function BotRow({
  teamId,
  bot,
  bots,
  provider,
  canWrite,
  refused,
  onRefused,
  onEdit,
  onRemove,
}: {
  teamId: string;
  bot: Bot;
  bots: Bot[];
  provider: string;
  canWrite: boolean;
  refused: string | null;
  onRefused: (why: string | null) => void;
  onEdit: (bot: Bot, token: boolean) => void;
  onRemove: (bot: Bot) => void;
}) {
  const words = hasWords(provider);
  const groups = hasGroups(provider);
  return (
    <>
      <TableRow>
        <TableCell>
          <span className="font-medium">{bot.name}</span>
          {bot.first ? (
            <span className="ml-2 rounded-full px-2 py-0.5 text-xs text-muted-foreground shadow-[inset_0_0_0_1px_var(--color-rule)]">
              first
            </span>
          ) : null}
        </TableCell>
        <TableCell label="Speaks for">
          <AgentCell
            teamId={teamId}
            bot={bot}
            bots={bots}
            canWrite={canWrite}
            onRefused={onRefused}
          />
        </TableCell>
        {groups ? <TableCell label="Answers in">{answersInWords(bot.answers_in)}</TableCell> : null}
        {words ? (
          <TableCell label={wordHead(provider)}>
            {bot.trigger_word ? (
              <span className="rounded px-1.5 py-0.5 font-mono text-xs shadow-[inset_0_0_0_1px_var(--color-rule)]">
                {bot.trigger_word}
              </span>
            ) : (
              <span className="text-muted-foreground">
                {saidAloud(provider)
                  ? "Its agent's name. Hears the rest"
                  : "None: every other message"}
              </span>
            )}
          </TableCell>
        ) : null}
        <TableCell label="Added" className="whitespace-nowrap text-muted-foreground">
          <Time iso={bot.created_at} />
        </TableCell>
        <TableCell className="text-right stacked:justify-end">
          {canWrite ? <BotMenu bot={bot} onEdit={onEdit} onRemove={onRemove} /> : null}
        </TableCell>
      </TableRow>
      {refused ? (
        <tr>
          <td colSpan={4 + Number(words) + Number(groups)} className="px-3 pb-3">
            <p role="alert" className="flex gap-2 rounded-md bg-failed/6 px-3 py-2 text-sm">
              <CircleX aria-hidden className="mt-0.5 size-4 shrink-0 text-failed" />
              {refused}
            </p>
          </td>
        </tr>
      ) : null}
    </>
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
  /** Opens the sheet on a bot (null adds one); token opens it on replacing the bot's token. */
  onEdit: (bot: Bot | null, token: boolean) => void;
}) {
  const bots = useBots(teamId, channel.id);
  // Kept once the dialog closes, so it slides shut still naming its bot.
  const [removing, setRemoving] = useState<{ bot: Bot; open: boolean } | null>(null);
  const [refused, setRefused] = useState<Record<string, string | null>>({});
  const words = hasWords(channel.provider);
  const groups = hasGroups(channel.provider);

  return (
    <div className="space-y-3">
      <Settled query={bots} what={`the bots of ${channel.name}`} loading="Loading bots">
        {({ items: all, more }) =>
          all.length === 0 ? (
            <EmptyState
              title="No bots yet"
              body={`Nothing in ${channel.name} answers until a bot speaks for an agent.`}
              action={
                canWrite ? (
                  <Button size="sm" onClick={() => onEdit(null, false)}>
                    <Plus aria-hidden />
                    Add a bot
                  </Button>
                ) : undefined
              }
            />
          ) : (
            <>
              <Table aria-label={`Bots of ${channel.name}`}>
                <TableHeader>
                  <tr>
                    <TableHead>Bot</TableHead>
                    <TableHead>Speaks for</TableHead>
                    {groups ? <TableHead>Answers in</TableHead> : null}
                    {words ? <TableHead>{wordHead(channel.provider)}</TableHead> : null}
                    <TableHead>Added</TableHead>
                    <TableHead>
                      <span className="sr-only">Actions</span>
                    </TableHead>
                  </tr>
                </TableHeader>
                <TableBody>
                  {all.map((b) => (
                    <BotRow
                      key={b.id}
                      teamId={teamId}
                      bot={b}
                      bots={all}
                      provider={channel.provider}
                      canWrite={canWrite}
                      refused={refused[b.id] ?? null}
                      onRefused={(w) => setRefused((r) => ({ ...r, [b.id]: w }))}
                      onEdit={onEdit}
                      onRemove={(bot) => setRemoving({ bot, open: true })}
                    />
                  ))}
                </TableBody>
              </Table>
              {more ? (
                <p role="note" className="text-xs text-muted-foreground">
                  Showing the first {all.length} bots: the channel has more than this page reads.
                </p>
              ) : null}
            </>
          )
        }
      </Settled>
      {removing ? (
        <RemoveBot
          key={removing.bot.id}
          teamId={teamId}
          bot={removing.bot}
          open={removing.open}
          onOpenChange={(open) => setRemoving((r) => (r ? { ...r, open } : r))}
        />
      ) : null}
    </div>
  );
}
