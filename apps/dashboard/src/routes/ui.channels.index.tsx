import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { Clock, Plus, TriangleAlert } from "lucide-react";
import { useState } from "react";

import { createChannel, listTeamPendingSenders } from "@/api";
import { useTeamChannels } from "@/api/channels";
import { usePermissions } from "@/api/permissions";
import { useCurrentTeam } from "@/api/session";
import type { CreatedChannel, ListedChannel } from "@/api/types";
import { useAgentsKnown } from "@/components/agent-picker";
import { AnswersInChoice } from "@/components/answers-in";
import { ChannelAgentField } from "@/components/channel-agent";
import { ChannelStateWord, PlatformIcon } from "@/components/channels/platform";
import { MadeResult, resultTitle, SecretField, SlackAppSteps } from "@/components/channels/setup";
import { Time } from "@/components/facts";
import { LinkNumber } from "@/components/link-number";
import { Field, ReadOnlyNote } from "@/components/registry-bits";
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
import { Skeleton } from "@/components/ui/skeleton";
import { SwitchField } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { EmptyState, PageHeader } from "@/components/ui-bits";
import {
  type ChannelDraft,
  CUSTOM,
  channelNameProblem,
  channelRequest,
  DASHBOARD,
  EMPTY_CHANNEL,
  isQuiet,
  MAX_NAME,
  notifies,
  PROVIDER_HINTS,
  PROVIDERS,
  providerName,
  SLACK,
  TELEGRAM,
  TRIGGER_WORD_MAX,
  WHATSAPP,
} from "@/lib/channels";
import { count } from "@/lib/runs";
import { cn } from "@/lib/utils";

type ChannelsSearch = { platform?: string | undefined };

/** The platform filter in the address; anything else is no filter. */
export function channelsSearch(search: Record<string, unknown>): ChannelsSearch {
  const p = search.platform;
  const known = [...PROVIDERS.map(([v]) => v), DASHBOARD];
  return { platform: typeof p === "string" && known.includes(p) ? p : undefined };
}

export const Route = createFileRoute("/ui/channels/")({
  validateSearch: channelsSearch,
  component: Channels,
});

const WRITE = "channel:write";
const READ_ALL = "session:read_all";

/** How many of the team's waiting senders wait on each channel, from the team's one queue. */
function useWaitingByChannel(teamId: string | null, canRead: boolean) {
  return useQuery({
    queryKey: ["team-pending", teamId, "by-channel"],
    queryFn: async () => {
      const page = await listTeamPendingSenders(teamId as string, null, 100);
      const by = new Map<string, number>();
      for (const p of page.items) by.set(p.channel_id, (by.get(p.channel_id) ?? 0) + 1);
      return { by, more: Boolean(page.next_cursor) };
    },
    enabled: Boolean(teamId) && canRead,
  });
}

function Channels() {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const search = Route.useSearch();
  const setSearch = Route.useNavigate();
  const { teamId } = useCurrentTeam();
  const perms = usePermissions(teamId);
  const canWrite = perms.can(WRITE);
  const readsAll = perms.can(READ_ALL);
  const [adding, setAdding] = useState(false);

  const channels = useTeamChannels(teamId);
  const waiting = useWaitingByChannel(teamId, perms.can("channel:read"));
  const all = channels.data ?? [];
  const rows = search.platform ? all.filter((c) => c.provider === search.platform) : all;
  // The brain counts only the sessions this person may open, so only someone
  // who reads every conversation can call a channel quiet.
  const quiet = channels.data && readsAll ? all.filter(isQuiet).length : 0;
  const platforms = [...PROVIDERS.map(([v]) => v), DASHBOARD].filter((p) =>
    all.some((c) => c.provider === p),
  );
  const open = (c: ListedChannel) =>
    void navigate({ to: "/ui/channels/$channelId", params: { channelId: c.id } });

  return (
    <div className="space-y-5">
      <PageHeader
        title="Channels"
        finding={quiet > 0 ? `${count(quiet, "channel")} had no message in the last day.` : null}
        description="Where messages reach the team. A channel is an account on a platform: a Slack workspace, a Telegram account, a WhatsApp number, your own webhook, the dashboard. Its bots each speak for one agent."
        actions={
          canWrite ? (
            <Button size="sm" onClick={() => setAdding(true)}>
              <Plus aria-hidden />
              Connect a channel
            </Button>
          ) : null
        }
      />

      {teamId && !perms.isPending && !canWrite ? (
        <ReadOnlyNote permission={WRITE} what="channels" />
      ) : null}

      {!teamId ? (
        <EmptyState title="No team" body="Join or create a team to see its channels." />
      ) : channels.isPending ? (
        <div className="space-y-1" role="status" aria-label="Loading channels">
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
        </div>
      ) : channels.isError ? (
        <ErrorState
          what="the channels"
          error={channels.error}
          onRetry={() => channels.refetch()}
          retrying={channels.isRefetching}
        />
      ) : all.length === 0 ? (
        <EmptyState
          title="No channels yet"
          body="A channel is an account your agents talk through: a Slack workspace, a Telegram bot, a WhatsApp number, or your own webhook. Each bot in it speaks for one agent."
        />
      ) : (
        <div className="space-y-3">
          {platforms.length > 1 ? (
            <fieldset className="flex flex-wrap gap-2">
              <legend className="sr-only">Platform</legend>
              <PlatformChip
                label={`All ${all.length}`}
                on={!search.platform}
                onClick={() => void setSearch({ search: {}, replace: true })}
              />
              {platforms.map((p) => (
                <PlatformChip
                  key={p}
                  label={`${providerName(p)} ${all.filter((c) => c.provider === p).length}`}
                  on={search.platform === p}
                  onClick={() => void setSearch({ search: { platform: p }, replace: true })}
                />
              ))}
            </fieldset>
          ) : null}
          <Table stack="md" aria-label="Channels in this team">
            <TableHeader>
              <tr>
                <TableHead>Channel</TableHead>
                <TableHead>Bots</TableHead>
                <TableHead className="text-right">Waiting</TableHead>
                <TableHead>Last message</TableHead>
                {readsAll ? <TableHead>State</TableHead> : null}
              </tr>
            </TableHeader>
            <TableBody>
              {rows.map((c) => (
                <TableRow key={c.id} onOpen={() => open(c)}>
                  <TableCell className="sm:max-w-0 sm:w-2/5 stacked:w-auto stacked:max-w-none">
                    <span className="flex min-w-0 items-center gap-2.5">
                      <PlatformIcon provider={c.provider} />
                      <span className="min-w-0">
                        <Link
                          to="/ui/channels/$channelId"
                          params={{ channelId: c.id }}
                          tabIndex={-1}
                          className="block truncate font-medium hover:underline"
                        >
                          {c.name}
                        </Link>
                        <span className="block truncate text-xs text-muted-foreground">
                          {providerName(c.provider)}
                        </span>
                      </span>
                    </span>
                  </TableCell>
                  <TableCell label="Bots">
                    <BotAgents channel={c} />
                  </TableCell>
                  <TableCell label="Waiting" className="text-right tabular-nums">
                    <Waiting n={waiting.data?.by.get(c.id)} known={waiting.isSuccess} channel={c} />
                  </TableCell>
                  <TableCell
                    label="Last message"
                    className="whitespace-nowrap text-muted-foreground"
                  >
                    {c.last_message_at ? <Time iso={c.last_message_at} /> : "Never"}
                  </TableCell>
                  {readsAll ? (
                    <TableCell label="State">
                      <ChannelStateWord channel={c} readsAll />
                    </TableCell>
                  ) : null}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      {teamId && canWrite ? (
        <ConnectSheet
          teamId={teamId}
          open={adding}
          onClose={() => setAdding(false)}
          onCreated={() => void qc.invalidateQueries({ queryKey: ["channels", teamId] })}
          onOpenChannel={(id) => {
            setAdding(false);
            void navigate({ to: "/ui/channels/$channelId", params: { channelId: id } });
          }}
        />
      ) : null}
    </div>
  );
}

function PlatformChip({ label, on, onClick }: { label: string; on: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      aria-pressed={on}
      onClick={onClick}
      className={cn(
        "inline-flex h-8 items-center rounded-full border px-3 text-xs transition-colors duration-150 focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none",
        on
          ? "border-foreground bg-foreground text-background"
          : "border-border-strong hover:bg-foreground/6",
      )}
    >
      {label}
    </button>
  );
}

/** The agents a channel's bots speak for: three, then how many more. */
function BotAgents({ channel }: { channel: ListedChannel }) {
  if (channel.provider === DASHBOARD)
    return <span className="text-xs text-muted-foreground">Picked in each conversation</span>;
  if (channel.provider === CUSTOM)
    return <span className="text-xs text-muted-foreground">One agent answers; no bots</span>;
  const agents = channel.bot_agents ?? [];
  const more = (channel.bot_count ?? agents.length) - agents.length;
  if (agents.length === 0) return <span className="text-xs text-muted-foreground">No bots</span>;
  return (
    <span className="flex flex-wrap items-center gap-1">
      {agents.map((a) => (
        <span key={a} className="max-w-[14ch] truncate rounded-full bg-card px-2 py-0.5 text-xs">
          {a}
        </span>
      ))}
      {more > 0 ? <span className="text-xs text-muted-foreground">+{more}</span> : null}
    </span>
  );
}

/** Who waits on a channel, linked to them; nothing for a reader who may not see the queue. */
function Waiting({
  n,
  known,
  channel,
}: {
  n: number | undefined;
  known: boolean;
  channel: ListedChannel;
}) {
  if (!known) return <span className="text-muted-foreground">—</span>;
  if (!n) return <span className="text-muted-foreground">0</span>;
  return (
    <Link
      to="/ui/channels/$channelId"
      params={{ channelId: channel.id }}
      search={{ tab: "people" }}
      aria-label={`${count(n, "person", "people")} waiting on ${channel.name}`}
      className="inline-flex items-center gap-1 font-medium text-waiting underline underline-offset-4"
    >
      <Clock aria-hidden className="size-3.5" />
      {n}
    </Link>
  );
}

/**
 * Connecting a channel, in a sheet: the platform and the name the team calls
 * it, then its first bot, which is made with it (or, for a custom webhook,
 * the agent that answers and its secret), then what is left to do there.
 * Typed credentials live only in this sheet's state and go when it closes;
 * the request is a plain call, so the query cache never holds them.
 */
function ConnectSheet({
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
  const [draft, setDraft] = useState<ChannelDraft>(EMPTY_CHANNEL);
  const [step, setStep] = useState<1 | 2>(1);
  const [problem, setProblem] = useState<string | null>(null);
  const [pending, setPending] = useState(false);
  const [made, setMade] = useState<CreatedChannel | null>(null);
  const [warned, setWarned] = useState(false);
  // Connect waits until the team's agents are known: with none, nothing
  // could answer a channel made now, and the form says so.
  const agents = useAgentsKnown(teamId);
  const set = (patch: Partial<ChannelDraft>) => {
    setDraft((d) => ({ ...d, ...patch }));
    setProblem(null);
  };

  const reset = () => {
    setDraft(EMPTY_CHANNEL);
    setStep(1);
    setProblem(null);
    setMade(null);
    setWarned(false);
  };
  // Closing forgets everything typed, the secret included; a secret shown
  // once asks first.
  // stored: the person said the secret is kept, so nothing is asked.
  const close = (stored = false) => {
    if (!stored && made?.signing_secret && !made.connected && !warned) {
      setWarned(true);
      return;
    }
    const id = made?.id;
    reset();
    if (id) onOpenChannel(id);
    else onClose();
  };

  const submit = async () => {
    const body = channelRequest(draft);
    if (typeof body === "string") {
      setProblem(body);
      return;
    }
    setPending(true);
    setProblem(null);
    try {
      const created = await createChannel(teamId, body);
      setDraft(EMPTY_CHANNEL);
      onCreated();
      setMade(created);
    } catch (err) {
      setProblem(err instanceof Error ? err.message : String(err));
    } finally {
      setPending(false);
    }
  };

  const p = draft.provider;
  return (
    <Sheet open={open} onOpenChange={(o) => (o ? null : close())}>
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
            {warned ? (
              <p role="alert" className="text-sm">
                The signing secret can't be shown again once this closes. Close again if it is
                stored.
              </p>
            ) : null}
            <SheetFooter>
              <Button type="button" onClick={() => close(true)}>
                {made.can_pair
                  ? "Open the channel"
                  : made.signing_secret && !made.connected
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
                if (named) setProblem(named);
                else setStep(2);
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
                    {PROVIDERS.map(([value, word]) => (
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
                          <span className="block text-sm font-medium">{word}</span>
                          <span className="block text-xs text-muted-foreground">
                            {PROVIDER_HINTS[value]}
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
                    maxLength={MAX_NAME}
                    placeholder={p === SLACK ? "Acme Slack" : p === WHATSAPP ? "Support line" : ""}
                    onChange={(e) => set({ name: e.target.value })}
                  />
                </Field>
              </>
            ) : (
              <SecondStep teamId={teamId} draft={draft} set={set} />
            )}
            {problem ? (
              <p role="alert" className="text-sm text-destructive">
                {problem}
              </p>
            ) : null}
            <SheetFooter>
              {step === 2 ? (
                <Button type="button" variant="ghost" onClick={() => setStep(1)}>
                  Back
                </Button>
              ) : (
                <Button type="button" variant="ghost" onClick={() => close()}>
                  Cancel
                </Button>
              )}
              {step === 1 ? (
                <Button type="submit">Next</Button>
              ) : (
                <Button type="submit" loading={pending} disabled={agents.state !== "some"}>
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
      {notifies(p) && !draft.mine ? (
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
