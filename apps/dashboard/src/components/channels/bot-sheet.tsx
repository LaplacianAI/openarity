/**
 * Adding a bot to a channel, or changing one: the agent it speaks for first,
 * then what its platform asks for, then what is left to do there.
 */
import { useQueryClient } from "@tanstack/react-query";
import { KeyRound } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { addBot, updateBot } from "@/api";
import type { AddBotRequest, AddedBot, Bot, ListedChannel } from "@/api/types";
import { AnswersInChoice } from "@/components/answers-in";
import { ChannelAgentField } from "@/components/channel-agent";
import { type Closing, useCredentialSheet } from "@/components/channels/credential-sheet";
import {
  CloseWarning,
  MadeResult,
  resultTitle,
  SecretField,
  SlackAppSteps,
} from "@/components/channels/setup";
import { CopyId } from "@/components/facts";
import { Field } from "@/components/registry-bits";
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
  hookAddress,
  INTERACTIVITY,
  MAX_NAME_BYTES,
  othersThan,
  providerName,
  SLACK,
  TELEGRAM,
  TRIGGER_WORD_MAX,
  WHATSAPP,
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
 * the ones it has.
 */
function BotFields({
  teamId,
  provider,
  draft,
  set,
  bots,
  bot,
  tokenOpen,
  setTokenOpen,
}: {
  teamId: string;
  provider: string;
  draft: BotDraft;
  set: (patch: Partial<BotDraft>) => void;
  bots: Bot[];
  bot: Bot | null;
  tokenOpen: boolean;
  setTokenOpen: (open: boolean) => void;
}) {
  const word = draft.triggerWord.trim();
  const wordIssue =
    provider === WHATSAPP && (bot === null || word !== (bot.trigger_word ?? ""))
      ? wordProblem(word, othersThan(bots, bot?.id))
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
          maxLength={MAX_NAME_BYTES}
          placeholder={draft.agent?.name ?? ""}
          onChange={(e) => set({ name: e.target.value })}
        />
      </Field>
      {provider === WHATSAPP ? (
        <Field
          label="Trigger word"
          htmlFor="bot-word"
          hint="A message must hold it to ask this bot. One bot of the number may go without one and answers every other message."
          error={wordIssue}
        >
          <Input
            id="bot-word"
            placeholder="@bill"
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
      {bot && (provider === SLACK || provider === TELEGRAM) ? (
        <details
          className="space-y-3 border-t border-rule pt-3"
          open={tokenOpen}
          onToggle={(e) => setTokenOpen(e.currentTarget.open)}
        >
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
      <AnswersInChoice
        name="bot-answers-in"
        value={draft.answersIn}
        onChange={(answersIn) => set({ answersIn })}
      />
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
 * The sheet that adds a bot to a channel (bot null) or changes one. It
 * starts afresh each time it opens, from the bot it opened on, and keeps that
 * bot while it slides shut. Until the channel's bots are read, nothing is
 * sent: the agent and word checks need them.
 */
export function BotSheet({
  teamId,
  channel,
  bots,
  bot,
  tokenFirst = false,
  open,
  onClose,
}: {
  teamId: string;
  channel: ListedChannel;
  /** The channel's bots; undefined until they are read. */
  bots: Bot[] | undefined;
  bot: Bot | null;
  /** Opens an edit on replacing the bot's token. */
  tokenFirst?: boolean;
  open: boolean;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const sheet = useCredentialSheet<BotDraft, AddedBot>(bot ? draftOf(bot) : EMPTY_BOT);
  const { draft, made } = sheet;
  const [subject, setSubject] = useState(bot);
  const [tokenOpen, setTokenOpen] = useState(tokenFirst);
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) {
      setSubject(bot);
      setTokenOpen(tokenFirst);
      sheet.reset(bot ? draftOf(bot) : EMPTY_BOT);
    }
  }
  const provider = channel.provider;
  const known = bots ?? [];

  const close = (how: Closing) => {
    const typed = draft.botToken !== "" || draft.secret !== "";
    if (!sheet.mayClose(how, { secret: Boolean(made?.signing_secret), typed: !made && typed }))
      return;
    sheet.reset();
    onClose();
  };

  const submit = async () => {
    if (!bots) return;
    const others = othersThan(bots, subject?.id);
    const body = subject
      ? botChanges(provider, subject, draft, others)
      : botRequest(provider, draft, others);
    if (typeof body === "string") {
      sheet.setProblem(body);
      return;
    }
    const answer = await sheet.send(() =>
      subject === null
        ? addBot(teamId, channel.id, body as AddBotRequest)
        : updateBot(teamId, channel.id, subject.id, body),
    );
    if (!answer) return;
    void qc.invalidateQueries({ queryKey: ["bots", teamId, channel.id] });
    void qc.invalidateQueries({ queryKey: ["channels", teamId] });
    const shown = resultToShow(answer, subject === null, body.credentials !== undefined);
    if (shown) {
      sheet.reset();
      sheet.setMade(shown);
      return;
    }
    toast.success(subject ? `${answer.name} is changed` : `${answer.name} is added`);
    sheet.reset();
    onClose();
  };

  const where = `${providerName(provider)} · ${channel.name}`;
  const warning = <CloseWarning text={sheet.warning} />;
  return (
    <Sheet open={open} onOpenChange={(o) => (o ? null : close("dismiss"))}>
      <SheetContent>
        {made ? (
          <>
            <SheetHeader>
              <SheetTitle>{resultTitle(made, subject ? "changed" : "added")}</SheetTitle>
              <SheetDescription>{where}</SheetDescription>
            </SheetHeader>
            <MadeResult made={made} kind="bot" />
            {warning}
            <SheetFooter>
              <Button type="button" onClick={() => close("done")}>
                {made.signing_secret ? "I have stored it" : "Done"}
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
              <SheetTitle>
                {subject ? `Edit ${subject.name}` : `Add a bot to ${channel.name}`}
              </SheetTitle>
              <SheetDescription>{where}</SheetDescription>
            </SheetHeader>
            <BotFields
              teamId={teamId}
              provider={provider}
              draft={draft}
              set={sheet.set}
              bots={known}
              bot={subject}
              tokenOpen={tokenOpen}
              setTokenOpen={setTokenOpen}
            />
            {sheet.problem ? (
              <p role="alert" className="text-sm text-destructive">
                {sheet.problem}
              </p>
            ) : null}
            {warning}
            <SheetFooter>
              <Button type="button" variant="ghost" onClick={() => close("cancel")}>
                Cancel
              </Button>
              <Button type="submit" loading={sheet.pending} disabled={!bots}>
                {subject ? "Save" : provider === WHATSAPP ? "Add" : "Check and add"}
              </Button>
            </SheetFooter>
          </form>
        )}
      </SheetContent>
    </Sheet>
  );
}
