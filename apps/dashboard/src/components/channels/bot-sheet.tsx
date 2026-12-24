/**
 * Adding a bot to a channel, or changing one: the agent it speaks for first,
 * then what its platform asks for, then what is left to do there.
 */
import { useQueryClient } from "@tanstack/react-query";
import { KeyRound } from "lucide-react";
import { toast } from "sonner";

import { addBot, updateBot } from "@/api";
import { botsKey, useBots } from "@/api/channels";
import type { AddedBot, Bot, ListedChannel } from "@/api/types";
import { AnswersInChoice } from "@/components/answers-in";
import { ChannelAgentField } from "@/components/channel-agent";
import { type Closing, useCredentialSheet } from "@/components/channels/credential-sheet";
import {
  CloseWarning,
  MadeResult,
  resultTitle,
  SecretField,
  SendingNote,
  SlackAppSteps,
  secretToStore,
} from "@/components/channels/setup";
import { CopyId } from "@/components/facts";
import { Field } from "@/components/registry-bits";
import { ErrorState } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import {
  type BotDraft,
  botChanges,
  botRequest,
  draftOf,
  EMPTY_BOT,
  hasGroups,
  hasTokens,
  hasWords,
  hookAddress,
  INTERACTIVITY,
  othersThan,
  providerName,
  SLACK,
  saidAloud,
  TELEGRAM,
  TRIGGER_WORD_MAX,
  wordProblem,
} from "@/lib/channels";

/** Agents that have a bot in the channel already, each with which: listed, never picked. */
export function takenAgents(bots: Bot[], except?: Bot | null): Record<string, string> {
  const out: Record<string, string> = {};
  for (const b of bots) {
    if (b.id !== except?.id) out[b.agent_id] = `Has a bot here: ${b.name}`;
  }
  return out;
}

/**
 * What a bot is, as the sheet asks for it. On edit the platform's
 * credentials are folded under "Replace its token": left alone, the bot keeps
 * the ones it has. The fold opens as tokenFirst says each time the sheet
 * opens, as the sheet's content is made afresh then.
 */
function BotFields({
  teamId,
  provider,
  draft,
  set,
  bots,
  bot,
  tokenFirst,
}: {
  teamId: string;
  provider: string;
  draft: BotDraft;
  set: (patch: Partial<BotDraft>) => void;
  bots: Bot[];
  bot: Bot | null;
  tokenFirst: boolean;
}) {
  const word = draft.triggerWord.trim();
  const wordIssue =
    hasWords(provider) && (bot === null || word !== (bot.trigger_word ?? ""))
      ? wordProblem(provider, word, othersThan(bots, bot?.id))
      : null;
  const appName = draft.name.trim() || draft.agent?.name || "";
  return (
    <>
      <ChannelAgentField
        teamId={teamId}
        label="Speaks for"
        value={draft.agent}
        onChange={(agent) => set({ agent })}
        unavailable={takenAgents(bots, bot)}
        hint={
          bot
            ? "Its next message is the new agent's. A run the old one has at work finishes as it would."
            : "An agent has one bot in a channel. The bot is named after it unless you name it."
        }
      />
      <Field
        label="Bot name"
        htmlFor="bot-name"
        hint={
          bot
            ? "Shown in this channel's list."
            : provider === SLACK
              ? "Shown here, and as the Slack app's name. The agent's unless you change it."
              : "Shown in this channel's list. The agent's unless you change it."
        }
      >
        <Input
          id="bot-name"
          value={draft.name}
          placeholder={draft.agent?.name ?? ""}
          onChange={(e) => set({ name: e.target.value })}
        />
      </Field>
      {hasWords(provider) ? (
        <Field
          label={saidAloud(provider) ? "What people call it" : "Trigger word"}
          htmlFor="bot-word"
          hint={
            saidAloud(provider)
              ? "Said among the first three words: “Coder, why is the build red?” One bot may go without: it goes by its agent's name, and hears what is for nobody else."
              : "A message must hold it to ask this bot. One bot of the number may go without one and answers every other message."
          }
          error={wordIssue}
        >
          <Input
            id="bot-word"
            placeholder={saidAloud(provider) ? "Coder" : "@bill"}
            autoComplete="off"
            spellCheck={false}
            maxLength={TRIGGER_WORD_MAX}
            value={draft.triggerWord}
            onChange={(e) => set({ triggerWord: e.target.value })}
          />
        </Field>
      ) : null}
      {provider === SLACK && !bot ? (
        <SlackAppSteps
          appName={appName}
          token={draft.botToken}
          secret={draft.secret}
          onToken={(botToken) => set({ botToken })}
          onSecret={(secret) => set({ secret })}
        />
      ) : null}
      {provider === TELEGRAM && !bot ? (
        <SecretField
          id="bot-token"
          label="Bot token"
          hint="From @BotFather. Kept by the brain, never shown again."
          value={draft.botToken}
          onChange={(botToken) => set({ botToken })}
        />
      ) : null}
      {bot && provider === SLACK ? (
        <div className="space-y-1.5">
          <p className="text-sm font-medium">Its addresses in Slack</p>
          <p className="text-xs text-muted-foreground">
            {bot.hook_url
              ? "Event Subscriptions' Request URL, then Interactivity's, as its Slack app has them."
              : "This brain has no public address: these are the paths on its webhook listener, for events and then Interactivity."}
          </p>
          <CopyId value={hookAddress(bot)} label="Request URL" wrap />
          <CopyId
            value={`${hookAddress(bot)}${INTERACTIVITY}`}
            label="Interactivity Request URL"
            wrap
          />
        </div>
      ) : null}
      {bot && hasTokens(provider) ? (
        <details className="space-y-3 border-t border-rule pt-3" open={tokenFirst}>
          <summary className="flex cursor-pointer items-center gap-2 text-sm font-medium">
            <KeyRound aria-hidden className="size-4 text-muted-foreground" />
            Replace its token
          </summary>
          <div className="mt-3 space-y-3">
            <SecretField
              id="bot-token"
              label="New bot token"
              hint={
                provider === SLACK
                  ? "Checked with Slack before it replaces the old one, which must be the same workspace's."
                  : "Checked with Telegram before it replaces the old one. A token for another bot lets the old bot go."
              }
              value={draft.botToken}
              onChange={(botToken) => set({ botToken })}
            />
            {provider === SLACK ? (
              <SecretField
                id="bot-secret"
                label="New signing secret (optional)"
                hint="Left empty, it keeps the one it has."
                value={draft.secret}
                onChange={(secret) => set({ secret })}
              />
            ) : null}
          </div>
        </details>
      ) : null}
      {hasGroups(provider) ? (
        <AnswersInChoice
          name="bot-answers-in"
          value={draft.answersIn}
          onChange={(answersIn) => set({ answersIn })}
        />
      ) : null}
    </>
  );
}

/**
 * The result the sheet shows once the brain has answered, or null when
 * nothing is left to do or read and it closes. A Slack bot just added still
 * needs its Request URL pasted; a Telegram bot the brain could not point
 * needs the command; the brain's warnings are always read. A bot the brain
 * pointed has nothing to do with its signing secret, so it is not shown.
 */
export function resultToShow(
  answer: AddedBot,
  adding: boolean,
  newCredentials: boolean,
): AddedBot | null {
  const unpointed = answer.provider === TELEGRAM && !answer.connected;
  const step = adding ? answer.provider === SLACK || unpointed : newCredentials && unpointed;
  if (!step && !answer.warnings?.length) return null;
  return answer.connected ? { ...answer, signing_secret: undefined } : answer;
}

/**
 * What a save sends, or the sentence saying why it can't be sent: an add
 * for a new bot, else only what changed, and whether it carries a new token,
 * which may leave a step to do.
 */
function saveOf(
  teamId: string,
  channel: ListedChannel,
  bot: Bot | null,
  draft: BotDraft,
  bots: Bot[],
): { call: () => Promise<AddedBot>; newCredentials: boolean } | string {
  const others = othersThan(bots, bot?.id);
  if (bot === null) {
    const body = botRequest(channel.provider, draft, others);
    if (typeof body === "string") return body;
    return { call: () => addBot(teamId, channel.id, body), newCredentials: true };
  }
  const changes = botChanges(channel.provider, bot, draft, others);
  if (typeof changes === "string") return changes;
  return {
    call: () => updateBot(teamId, channel.id, bot.id, changes),
    newCredentials: changes.credentials !== undefined,
  };
}

/**
 * The sheet that adds a bot to a channel (bot null) or changes one. It
 * starts afresh each time it opens, from the bot it opened on; the page keeps
 * that bot while it slides shut. Until the channel's bots are read, nothing is
 * sent, as the agent and word checks need them; a read that fails says so.
 */
export function BotSheet({
  teamId,
  channel,
  bot,
  tokenFirst = false,
  open,
  onClose,
}: {
  teamId: string;
  channel: ListedChannel;
  bot: Bot | null;
  /** Opens an edit on replacing the bot's token. */
  tokenFirst?: boolean;
  open: boolean;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  // Read only while it is open: the page's other tabs need no bots.
  const read = useBots(teamId, channel.id, open);
  const bots = read.data?.items;
  const sheet = useCredentialSheet<BotDraft, AddedBot>({
    open,
    start: () => (bot ? draftOf(bot) : EMPTY_BOT),
    typed: (d) => d.botToken !== "" || d.secret !== "",
    secret: secretToStore,
  });
  const { draft, made } = sheet;
  const provider = channel.provider;

  const close = (how: Closing) => {
    if (sheet.leave(how)) onClose();
  };

  const submit = async () => {
    if (!bots) return;
    const save = saveOf(teamId, channel, bot, draft, bots);
    if (typeof save === "string") {
      sheet.check(save);
      return;
    }
    const answer = await sheet.submit(save.call);
    if (!answer) return;
    void qc.invalidateQueries({ queryKey: botsKey(teamId, channel.id) });
    void qc.invalidateQueries({ queryKey: ["channels", teamId] });
    const shown = resultToShow(answer, bot === null, save.newCredentials);
    if (shown) {
      sheet.show(shown);
      return;
    }
    toast.success(bot ? `${answer.name} is changed` : `${answer.name} is added`);
    close("done");
  };

  const platform = providerName(provider);
  // The app's channel goes by the app's own name, unless someone renamed it.
  const where = platform === channel.name ? platform : `${platform} · ${channel.name}`;
  const warning = <CloseWarning text={sheet.warning} />;
  return (
    <Sheet open={open} onOpenChange={(o) => (o ? null : close("dismiss"))}>
      <SheetContent>
        {made ? (
          <>
            <SheetHeader>
              <SheetTitle>{resultTitle(made, bot ? "changed" : "added")}</SheetTitle>
              <SheetDescription>{where}</SheetDescription>
            </SheetHeader>
            <MadeResult made={made} kind="bot" />
            {warning}
            <SheetFooter>
              <Button type="button" onClick={() => close("done")}>
                {secretToStore(made) ? "I have stored it" : "Done"}
              </Button>
            </SheetFooter>
          </>
        ) : (
          <form
            className="flex min-h-0 flex-1 flex-col gap-4"
            onSubmit={(e) => {
              e.preventDefault();
              void submit();
            }}
          >
            <SheetHeader>
              <SheetTitle>{bot ? `Edit ${bot.name}` : `Add a bot to ${channel.name}`}</SheetTitle>
              <SheetDescription>{where}</SheetDescription>
            </SheetHeader>
            <BotFields
              teamId={teamId}
              provider={provider}
              draft={draft}
              set={sheet.set}
              bots={bots ?? []}
              bot={bot}
              tokenFirst={tokenFirst}
            />
            {read.isError && !bots ? (
              <ErrorState
                what={`the bots of ${channel.name}, so nothing can be checked or saved yet`}
                error={read.error}
                onRetry={() => void read.refetch()}
                retrying={read.isRefetching}
              />
            ) : null}
            {sheet.problem ? (
              <p role="alert" className="text-sm text-destructive">
                {sheet.problem}
              </p>
            ) : null}
            {warning}
            <SendingNote pending={sheet.pending} />
            <SheetFooter>
              <Button
                type="button"
                variant="ghost"
                disabled={sheet.pending}
                onClick={() => close("cancel")}
              >
                Cancel
              </Button>
              <Button type="submit" loading={sheet.pending} disabled={!bots}>
                {bot ? "Save" : hasWords(provider) ? "Add" : "Check and add"}
              </Button>
            </SheetFooter>
          </form>
        )}
      </SheetContent>
    </Sheet>
  );
}
