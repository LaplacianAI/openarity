/**
 * Connecting a channel, in a sheet: the platform and the name the team calls
 * it, then its first bot, then what is left to do there.
 */
import { TriangleAlert } from "lucide-react";
import { useState } from "react";

import { createChannel } from "@/api";
import type { CreatedChannel } from "@/api/types";
import { useAgentsKnown } from "@/components/agent-picker";
import { AnswersInChoice } from "@/components/answers-in";
import { ChannelAgentField } from "@/components/channel-agent";
import { type Closing, useCredentialSheet } from "@/components/channels/credential-sheet";
import { PlatformIcon } from "@/components/channels/platform";
import {
  CloseWarning,
  MadeResult,
  resultTitle,
  SecretField,
  SendingNote,
  SlackAppSteps,
  secretToStore,
} from "@/components/channels/setup";
import { LinkNumber } from "@/components/link-number";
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
import { SwitchField } from "@/components/ui/switch";
import {
  type ChannelDraft,
  CONNECTABLE,
  CUSTOM,
  channelNameProblem,
  channelRequest,
  EMPTY_CHANNEL,
  hasBots,
  MAX_NAME_BYTES,
  PROVIDER_INFO,
  providerName,
  SLACK,
  TELEGRAM,
  TRIGGER_WORD_MAX,
  WHATSAPP,
} from "@/lib/channels";
import { cn } from "@/lib/utils";

/**
 * Connecting a channel, in a sheet: the platform and the name the team calls
 * it, then its first bot, which is made with it (or, for a custom webhook,
 * the agent that answers and its secret), then what is left to do there.
 * Typed credentials live only in this sheet's state and go when it closes;
 * the request is a plain call, so the query cache never holds them.
 */
export function ConnectSheet({
  teamId,
  open,
  onClose,
  onCreated,
  onOpenChannel,
}: {
  teamId: string;
  open: boolean;
  onClose: () => void;
  onCreated: () => void;
  onOpenChannel: (id: string) => void;
}) {
  const [step, setStep] = useState<1 | 2>(1);
  const sheet = useCredentialSheet<ChannelDraft, CreatedChannel>({
    open,
    start: () => EMPTY_CHANNEL,
    onOpen: () => setStep(1),
    typed: (d) => d.botToken !== "" || d.secret !== "",
    secret: secretToStore,
  });
  const { draft, set, made } = sheet;
  // Connect waits until the team's agents are known: with none, nothing
  // could answer a channel made now, and the form says so.
  const agents = useAgentsKnown(teamId);

  // Closing forgets everything typed, the secret included; what can't be
  // had again asks first. Only the result's own button opens the channel
  // made: dismissed, the sheet leaves the person on the list, the channel in it.
  const close = (how: Closing) => {
    const id = made?.id;
    if (!sheet.leave(how)) return;
    if (id && how === "done") onOpenChannel(id);
    else onClose();
  };

  const submit = async () => {
    const body = channelRequest(draft);
    if (typeof body === "string") {
      sheet.check(body);
      return;
    }
    const created = await sheet.submit(() => createChannel(teamId, body));
    if (!created) return;
    onCreated();
    sheet.show(created);
  };

  const p = draft.provider;
  const warning = <CloseWarning text={sheet.warning} />;
  return (
    <Sheet open={open} onOpenChange={(o) => (o ? null : close("dismiss"))}>
      <SheetContent>
        {made ? (
          <>
            <SheetHeader>
              <SheetTitle>
                {made.can_pair ? `Link ${made.name}` : resultTitle(made, "connected")}
              </SheetTitle>
              <SheetDescription>{providerName(made.provider)}</SheetDescription>
            </SheetHeader>
            {made.can_pair ? (
              <div className="space-y-3">
                <p className="text-sm text-muted-foreground">
                  On the phone with this number, open WhatsApp, then Linked devices, then Link a
                  device. Its bots answer once it is linked.
                </p>
                <LinkNumber teamId={teamId} channelId={made.id} word={made.trigger_word ?? ""} />
              </div>
            ) : (
              <MadeResult made={made} kind="channel" />
            )}
            {warning}
            <SheetFooter>
              <Button type="button" onClick={() => close("done")}>
                {made.can_pair
                  ? "Open the channel"
                  : secretToStore(made)
                    ? "I have stored it"
                    : "Done"}
              </Button>
            </SheetFooter>
          </>
        ) : (
          <form
            className="flex min-h-0 flex-1 flex-col gap-4"
            onSubmit={(e) => {
              e.preventDefault();
              if (step === 1) {
                const named = channelNameProblem(draft);
                if (sheet.check(named)) setStep(2);
                return;
              }
              void submit();
            }}
          >
            <SheetHeader>
              <SheetTitle>Connect a channel</SheetTitle>
              <SheetDescription>
                {step === 1
                  ? "Step 1 of 2: the platform, and what your team calls it."
                  : p === CUSTOM
                    ? `Step 2 of 2: who answers ${draft.name.trim()}, and its secret.`
                    : `Step 2 of 2: ${draft.name.trim()}'s first bot.`}
              </SheetDescription>
            </SheetHeader>
            {step === 1 ? (
              <>
                <fieldset className="space-y-2">
                  <legend className="mb-1.5 text-sm font-medium">Platform</legend>
                  <div className="grid gap-2 sm:grid-cols-2">
                    {CONNECTABLE.map((value) => (
                      <label
                        key={value}
                        className={cn(
                          "flex cursor-pointer items-start gap-3 rounded-lg border border-border-strong p-3 transition-[border-color,box-shadow,scale] duration-(--dur-press) ease-out active:scale-[0.98] has-[:checked]:border-primary has-[:checked]:shadow-[inset_0_0_0_1px_var(--color-primary)] has-[:focus-visible]:ring-[3px] has-[:focus-visible]:ring-ring/50",
                        )}
                      >
                        <input
                          type="radio"
                          name="channel-platform"
                          value={value}
                          checked={p === value}
                          onChange={() =>
                            set({
                              ...EMPTY_CHANNEL,
                              name: draft.name,
                              provider: value,
                            })
                          }
                          className="sr-only"
                        />
                        <PlatformIcon provider={value} />
                        <span className="min-w-0">
                          <span className="block text-sm font-medium">{providerName(value)}</span>
                          <span className="block text-xs text-muted-foreground">
                            {PROVIDER_INFO[value].hint}
                          </span>
                        </span>
                      </label>
                    ))}
                  </div>
                </fieldset>
                <Field
                  label="Name"
                  htmlFor="channel-name"
                  hint="What your team calls it: shown here, on approvals and in every conversation from it. Unique in the team."
                >
                  <Input
                    id="channel-name"
                    value={draft.name}
                    maxLength={MAX_NAME_BYTES}
                    placeholder={p === SLACK ? "Acme Slack" : p === WHATSAPP ? "Support line" : ""}
                    onChange={(e) => set({ name: e.target.value })}
                  />
                </Field>
              </>
            ) : (
              <SecondStep teamId={teamId} draft={draft} set={set} />
            )}
            {sheet.problem ? (
              <p role="alert" className="text-sm text-destructive">
                {sheet.problem}
              </p>
            ) : null}
            {warning}
            <SendingNote pending={sheet.pending} />
            <SheetFooter>
              {step === 2 ? (
                <Button
                  type="button"
                  variant="ghost"
                  disabled={sheet.pending}
                  onClick={() => setStep(1)}
                >
                  Back
                </Button>
              ) : (
                <Button type="button" variant="ghost" onClick={() => close("cancel")}>
                  Cancel
                </Button>
              )}
              {step === 1 ? (
                <Button type="submit">Next</Button>
              ) : (
                <Button type="submit" loading={sheet.pending} disabled={agents.state !== "some"}>
                  Connect
                </Button>
              )}
            </SheetFooter>
          </form>
        )}
      </SheetContent>
    </Sheet>
  );
}

/** The second step: the agent that answers, and what the platform asks for. */
function SecondStep({
  teamId,
  draft,
  set,
}: {
  teamId: string;
  draft: ChannelDraft;
  set: (patch: Partial<ChannelDraft>) => void;
}) {
  const p = draft.provider;
  return (
    <>
      <ChannelAgentField
        teamId={teamId}
        label={p === CUSTOM ? "Answered by" : "First bot speaks for"}
        value={draft.agent}
        onChange={(agent) => set({ agent })}
        hint={
          p === CUSTOM
            ? "It answers every message that names no other agent. You can give the channel another later."
            : "The channel's first bot, named after this agent. You can give it another agent later, and add more bots."
        }
      />
      {p === SLACK ? (
        <SlackAppSteps
          appName={draft.agent?.name ?? draft.name}
          token={draft.botToken}
          secret={draft.secret}
          onToken={(botToken) => set({ botToken })}
          onSecret={(secret) => set({ secret })}
        />
      ) : p === TELEGRAM ? (
        <SecretField
          id="channel-bot-token"
          label="Bot token"
          hint="From @BotFather. Kept by the brain, never shown again."
          value={draft.botToken}
          onChange={(botToken) => set({ botToken })}
        />
      ) : p === WHATSAPP ? (
        <p className="text-sm text-muted-foreground">
          A WhatsApp number linked as a device, as WhatsApp Web is. You link it next, from the
          phone. Use a number of the bot's own: a linked device is unofficial, and a number can be
          banned.
        </p>
      ) : (
        <SwitchField
          label="The provider gave me a signing secret"
          checked={draft.ownSecret}
          onCheckedChange={(on) => set({ ownSecret: on, secret: "" })}
        />
      )}
      {p === CUSTOM && draft.ownSecret ? (
        <SecretField
          id="channel-secret"
          label="Signing secret"
          hint="Slack's Signing Secret, Meta's App Secret. Sent once, kept in the secret store."
          value={draft.secret}
          onChange={(secret) => set({ secret })}
        />
      ) : null}
      {p === WHATSAPP ? (
        <fieldset className="space-y-1.5">
          <legend className="text-sm font-medium">Whose number is it?</legend>
          <div className="grid gap-1.5 text-sm">
            {(
              [
                [false, "The bot's own: a number only the team uses"],
                [true, "Mine: my own WhatsApp"],
              ] as const
            ).map(([mine, words]) => (
              <label key={String(mine)} className="flex cursor-pointer items-center gap-2">
                <input
                  type="radio"
                  name="channel-whose"
                  checked={draft.mine === mine}
                  onChange={() =>
                    set(
                      mine
                        ? { mine, answersIn: "everywhere", notify: false }
                        : { mine, answersIn: "everywhere", notify: true },
                    )
                  }
                  className="size-4 accent-primary"
                />
                {words}
              </label>
            ))}
          </div>
        </fieldset>
      ) : null}
      {p === WHATSAPP ? (
        <Field
          label="Trigger word"
          htmlFor="channel-trigger-word"
          hint={
            draft.mine
              ? "The agent answers only a message with this word in it, from you in any chat or from someone you let in."
              : "Optional. With one, a message must hold it to ask this bot, in groups and direct chats."
          }
        >
          <Input
            id="channel-trigger-word"
            placeholder="@Fduv"
            autoComplete="off"
            spellCheck={false}
            maxLength={TRIGGER_WORD_MAX}
            value={draft.triggerWord}
            onChange={(e) => set({ triggerWord: e.target.value })}
          />
        </Field>
      ) : null}
      {p === CUSTOM ? null : (
        <AnswersInChoice
          name="channel-answers-in"
          value={draft.answersIn}
          onChange={(answersIn) => set({ answersIn })}
        />
      )}
      {hasBots(p) && !draft.mine ? (
        <SwitchField
          label="Tell someone not yet let in that they are waiting"
          checked={draft.notify}
          onCheckedChange={(notify) => set({ notify })}
        />
      ) : null}
      {draft.mine ? (
        <p role="note" className="flex gap-2 text-sm">
          <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />
          <span>
            The agent answers as you, with typing shown, wherever it is called. Someone not yet let
            in is never told anything.
          </span>
        </p>
      ) : null}
    </>
  );
}
