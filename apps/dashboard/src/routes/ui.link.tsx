import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { Laptop, Lock, LogOut, type LucideIcon, MessageCircle } from "lucide-react";
import { type ReactNode, useState } from "react";

import { createChannel, linkDevice, listMyDeviceChannels } from "@/api";
import { usePermissions } from "@/api/permissions";
import { isTeamId, useCurrentTeam, useTeamOutsideList, useToken, useWhoami } from "@/api/session";
import { setSession } from "@/api/token";
import type { DeviceChannel, Team } from "@/api/types";
import { ChannelAgentField } from "@/components/channel-agent";
import { EntryFrame } from "@/components/entry-frame";
import { CopyId } from "@/components/facts";
import type { Picked } from "@/components/picker";
import { SignIn } from "@/components/sign-in";
import { ErrorState } from "@/components/states";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { chooseTheAgent } from "@/lib/ask";
import { DEVICE, providerName } from "@/lib/channels";
import { appAddress, deviceWord, type LinkAsk, linkAsk, whoAnswers } from "@/lib/link";

export const Route = createFileRoute("/ui/link")({
  // As it came: lib/link.ts reads what the app sent, and takes all of it or nothing.
  validateSearch: (search: Record<string, unknown>) => search,
  component: LinkPage,
});

const WRITE = "channel:write";

/** What one member sends an admin of a team whose app is not on: this page, for that team. */
function adminLink(teamId: string): string {
  return `${window.location.origin}/ui/link?team=${teamId}`;
}

/**
 * Linking the computer a person is at to their team. The app opens this page
 * in a new tab, which has no session, so it signs them in by itself; they see
 * what linking means and press once; and the browser hands the app its pass.
 *
 * Outside the shell: it is about one computer and one press. Nothing is
 * linked before the press, whatever the address says.
 */
function LinkPage() {
  const search = Route.useSearch();
  const token = useToken();
  const [afresh, setAfresh] = useState(false);
  const ask = linkAsk(search);
  const admins = typeof search.team === "string" && isTeamId(search.team) ? search.team : null;

  if (!ask && !admins) {
    return (
      <EntryFrame
        title="Start from the app"
        why="This page links a computer when the Openarity app opens it. Open the app and press Connect."
      />
    );
  }
  if (!token) {
    return ask ? (
      <SignIn
        auto
        afresh={afresh}
        title={`Sign in to link this ${deviceWord(ask.platform)}`}
        why="Then one press links it to your team."
      />
    ) : (
      <SignIn auto afresh={afresh} title="Sign in to turn the app on" why="For the whole team." />
    );
  }
  const notYou = (
    <NotYou
      onLeave={() => {
        setAfresh(true);
        setSession(null);
      }}
    />
  );
  return ask ? <LinkThis ask={ask} notYou={notYou} /> : <FromAMember id={admins} notYou={notYou} />;
}

/** Who is signed in, and the way for someone else to be, on this page alone. */
function NotYou({ onLeave }: { onLeave: () => void }) {
  const { label } = useWhoami();
  return (
    <p className="text-xs text-muted-foreground">
      {label ? (
        <>
          Signed in as <span className="break-all text-foreground">{label}</span>.{" "}
        </>
      ) : null}
      <button
        type="button"
        onClick={onLeave}
        className="font-medium text-foreground underline underline-offset-4"
      >
        Not you?
      </button>
    </p>
  );
}

const ANSWERED_KEY = "openarity.link.answered";

/**
 * Whether the app that asked was answered from this tab already. It takes one
 * answer, so someone who comes back with Back, from an app that is not there,
 * is told what to do and not asked again.
 */
const answered = {
  is(state: string): boolean {
    try {
      return window.sessionStorage.getItem(ANSWERED_KEY) === state;
    } catch {
      return false;
    }
  },
  set(state: string) {
    try {
      window.sessionStorage.setItem(ANSWERED_KEY, state);
    } catch {
      // They are asked again, which links nothing by itself.
    }
  },
};

/** A computer to link: to one team, one of several, or none that has the app yet. */
function LinkThis({ ask, notYou }: { ask: LinkAsk; notYou: ReactNode }) {
  const [left, setLeft] = useState<"linked" | "cancelled" | "before" | null>(() =>
    answered.is(ask.state) ? "before" : null,
  );
  const [turnedOn, setTurnedOn] = useState(false);
  const channels = useQuery({
    queryKey: ["device-channels"],
    queryFn: ({ signal }) => listMyDeviceChannels(signal),
  });
  const word = deviceWord(ask.platform);

  if (left === "linked") {
    return (
      <EntryFrame
        arrived
        title="Going back to the app"
        why="Nothing happened? The app was closed, or it waited too long. Press Connect there again."
      />
    );
  }
  if (left === "before") {
    return (
      <EntryFrame
        title="Press Connect in the app again"
        why={`This page has answered the app already. If this ${word} isn't linked, the app was closed, or it waited too long.`}
      />
    );
  }
  if (left === "cancelled") {
    return (
      <EntryFrame
        arrived
        title="Nothing was linked"
        why={`You can close this tab. To link this ${word} later, press Connect in the app again.`}
      />
    );
  }
  if (channels.data === undefined) {
    return (
      <EntryFrame title={`Link this ${word}`} why={ask.name}>
        {channels.isError ? (
          <ErrorState
            what="your teams"
            error={channels.error}
            onRetry={() => void channels.refetch()}
            retrying={channels.isFetching}
          />
        ) : (
          <Loading what="Looking for your teams" />
        )}
        {notYou}
      </EntryFrame>
    );
  }
  const cancel = () => setLeft("cancelled");
  return channels.data.items.length > 0 ? (
    <Choose
      ask={ask}
      items={channels.data.items}
      arrived={turnedOn}
      onLinked={() => setLeft("linked")}
      onCancel={cancel}
      notYou={notYou}
    />
  ) : (
    <NotOnYet word={word} onCancel={cancel} onTurnedOn={() => setTurnedOn(true)} notYou={notYou} />
  );
}

function Loading({ what }: { what: string }) {
  return (
    <div role="status" className="space-y-3">
      <span className="sr-only">{what}</span>
      <Skeleton aria-hidden className="h-4 w-3/4" />
      <Skeleton aria-hidden className="h-4 w-2/3" />
      <Skeleton aria-hidden className="h-9 w-full" />
    </div>
  );
}

/** The one press, and what it means, said before it. */
function Choose({
  ask,
  items,
  arrived,
  onLinked,
  onCancel,
  notYou,
}: {
  ask: LinkAsk;
  items: DeviceChannel[];
  /** Whether it comes right after turning the app on, here. */
  arrived: boolean;
  onLinked: () => void;
  onCancel: () => void;
  notYou: ReactNode;
}) {
  const { teams } = useCurrentTeam();
  // The first they may link to, so that the page opens on something to press.
  const [chosen, setChosen] = useState(() => items.find((c) => c.may_link)?.id ?? null);
  const channel = items.find((c) => c.id === chosen) ?? (items[0] as DeviceChannel);
  const word = deviceWord(ask.platform);
  const without = teams.filter((t) => !items.some((c) => c.team.id === t.id)).map((t) => t.name);

  const link = useMutation({
    mutationFn: () =>
      linkDevice(channel.team.id, channel.id, {
        name: ask.name,
        platform: ask.platform,
        challenge: ask.challenge,
      }),
    onSuccess: ({ pass }) => {
      answered.set(ask.state);
      onLinked();
      window.location.assign(appAddress(ask.port, pass, ask.state));
    },
  });

  return (
    <EntryFrame
      arrived={arrived}
      title={
        items.length === 1
          ? `Link this ${word} to ${channel.team.name}?`
          : `Link this ${word} to a team?`
      }
      why={
        <span className="inline-flex max-w-full items-center gap-2 text-foreground">
          <Laptop aria-hidden className="size-4 shrink-0 text-muted-foreground" />
          <span className="min-w-0 break-words">{ask.name}</span>
        </span>
      }
    >
      <div className="space-y-5">
        {items.length > 1 ? (
          <TeamSelect
            teams={items.map((c) => c.team)}
            value={channel.team.id}
            onChange={(id) => {
              link.reset();
              setChosen(items.find((c) => c.team.id === id)?.id ?? null);
            }}
          />
        ) : null}
        {channel.may_link ? (
          <ul className="space-y-2.5 text-sm">
            <Fact icon={MessageCircle}>You can talk to {whoAnswers(channel)} from it.</Fact>
            <Fact icon={Lock}>
              It opens your own chat with your agents, and nothing else you can do in Openarity.
            </Fact>
            <Fact icon={LogOut}>You or an admin can sign it out at any time.</Fact>
          </ul>
        ) : (
          <p role="note" className="text-sm text-muted-foreground">
            Your role in {channel.team.name} can't start runs, and talking to its agents does.
            Linking needs <span className="font-mono text-xs">run:write</span>: ask an admin of the
            team.
          </p>
        )}
        <div className="flex gap-2">
          <Button
            className="flex-1"
            disabled={!channel.may_link || link.isPending}
            onClick={() => link.mutate()}
          >
            {link.isPending ? "Linking…" : `Link this ${word}`}
          </Button>
          <Button variant="outline" onClick={onCancel}>
            Cancel
          </Button>
        </div>
        {link.isError ? (
          <p role="alert" className="text-sm text-destructive">
            It was not linked: {link.error.message}
          </p>
        ) : null}
        {without.length > 0 ? <Without names={without} /> : null}
        {notYou}
      </div>
    </EntryFrame>
  );
}

function Fact({ icon: Icon, children }: { icon: LucideIcon; children: ReactNode }) {
  return (
    <li className="flex gap-2.5">
      <Icon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
      <span className="min-w-0 break-words">{children}</span>
    </li>
  );
}

/** Why a team they are in is not offered: its app is not on. */
function Without({ names }: { names: string[] }) {
  const [first, ...rest] = names;
  return (
    <p className="text-xs text-muted-foreground">
      {rest.length === 0
        ? `Your other team, ${first}, hasn't turned the app on.`
        : `Your other teams, like ${first}, haven't turned the app on.`}
    </p>
  );
}

function TeamSelect({
  teams,
  value,
  onChange,
}: {
  teams: Pick<Team, "id" | "name">[];
  value: string;
  onChange: (id: string) => void;
}) {
  return (
    <div className="space-y-1.5">
      <span id="link-team" className="block text-sm font-medium">
        Team
      </span>
      <Select value={value} onValueChange={onChange}>
        <SelectTrigger aria-labelledby="link-team" className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {teams.map((t) => (
            <SelectItem key={t.id} value={t.id}>
              {t.name}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  );
}

/** None of their teams has the app: an admin of one turns it on here, and anyone else gets a link for theirs. */
function NotOnYet({
  word,
  onCancel,
  onTurnedOn,
  notYou,
}: {
  word: string;
  onCancel: () => void;
  onTurnedOn: () => void;
  notYou: ReactNode;
}) {
  const { teamId, teams, isPending, isError, error, retry, choose } = useCurrentTeam();
  const team = teams.find((t) => t.id === teamId);

  if (isPending || isError || !team) {
    return (
      <EntryFrame
        title={isPending || isError ? `Link this ${word}` : "You are in no team yet"}
        why={
          isPending || isError
            ? ""
            : "Ask an admin of your team to add you. Then press Connect in the app again."
        }
      >
        {isPending ? <Loading what="Looking for your teams" /> : null}
        {isError ? <ErrorState what="your teams" error={error} onRetry={retry} /> : null}
        {notYou}
      </EntryFrame>
    );
  }
  return (
    <TurnOn
      key={team.id}
      team={team}
      title={
        teams.length === 1
          ? `${team.name} hasn't turned the app on yet`
          : "None of your teams has turned the app on yet"
      }
      otherwise="Then press Connect in the app again."
      picker={
        teams.length > 1 ? <TeamSelect teams={teams} value={team.id} onChange={choose} /> : null
      }
      onCancel={onCancel}
      onTurnedOn={onTurnedOn}
      notYou={notYou}
    />
  );
}

/** Turning the app on for a team: a form for who may, and for anyone else a link to send to who does. */
function TurnOn({
  team,
  title,
  otherwise,
  picker,
  onCancel,
  onTurnedOn,
  notYou,
}: {
  team: Pick<Team, "id" | "name">;
  title: string;
  /** What to do once an admin has done it. */
  otherwise: string;
  picker?: ReactNode;
  onCancel?: () => void;
  onTurnedOn: (channelId: string) => void;
  notYou: ReactNode;
}) {
  const perms = usePermissions(team.id);
  const qc = useQueryClient();
  const [agent, setAgent] = useState<Picked | null>(null);
  const [missing, setMissing] = useState(false);
  const [copied, setCopied] = useState<boolean | null>(null);

  const turnOn = useMutation({
    mutationFn: (agentId: string) =>
      createChannel(team.id, {
        provider: DEVICE,
        name: providerName(DEVICE),
        agent_id: agentId,
      }),
    onSuccess: (channel) => {
      onTurnedOn(channel.id);
      void qc.invalidateQueries({ queryKey: ["channels", team.id] });
      return qc.invalidateQueries({ queryKey: ["device-channels"] });
    },
  });

  if (perms.isPending) {
    return (
      <EntryFrame title={title} why="">
        <Loading what="Reading what you may do" />
      </EntryFrame>
    );
  }
  if (!perms.can(WRITE)) {
    const url = adminLink(team.id);
    const copy = async () => {
      try {
        await navigator.clipboard.writeText(url);
        setCopied(true);
      } catch {
        setCopied(false); // refused, or no clipboard over plain http
      }
    };
    return (
      <EntryFrame title={title} why={`An admin does that once for the whole team. ${otherwise}`}>
        <div className="space-y-5">
          {picker}
          <div className="space-y-2">
            <Button className="w-full" onClick={() => void copy()}>
              {copied ? "Copied" : "Copy a link for your admin"}
            </Button>
            {copied === false ? (
              <div role="alert" className="space-y-1 text-xs text-muted-foreground">
                <p>This browser would not copy it. Select it and copy it by hand:</p>
                <CopyId value={url} label="link" wrap />
              </div>
            ) : null}
          </div>
          {notYou}
        </div>
      </EntryFrame>
    );
  }
  return (
    <EntryFrame
      title={title}
      why="You can do it now for the whole team. Pick the agent that answers first."
    >
      <form
        className="space-y-5"
        onSubmit={(e) => {
          e.preventDefault();
          setMissing(!agent);
          if (agent) turnOn.mutate(agent.id);
        }}
      >
        {picker}
        <div className="space-y-1.5">
          <ChannelAgentField
            teamId={team.id}
            value={agent}
            onChange={(a) => {
              setAgent(a);
              setMissing(false);
            }}
            hint="It answers whatever is for no other agent. You can add more later."
          />
          {missing ? (
            <p role="alert" className="text-xs text-destructive">
              {chooseTheAgent("it")}
            </p>
          ) : null}
        </div>
        <div className="flex gap-2">
          <Button type="submit" className="flex-1" disabled={turnOn.isPending || turnOn.isSuccess}>
            {turnOn.isPending || turnOn.isSuccess ? "Turning it on…" : "Turn it on"}
          </Button>
          {onCancel ? (
            <Button type="button" variant="outline" onClick={onCancel}>
              Not now
            </Button>
          ) : null}
        </div>
        {turnOn.isError ? (
          <p role="alert" className="text-sm text-destructive">
            It was not turned on: {turnOn.error.message}
          </p>
        ) : null}
        {notYou}
      </form>
    </EntryFrame>
  );
}

/** The link a member copied for their admin: turning the app on for that team, with no computer to link. */
function FromAMember({ id, notYou }: { id: string | null; notYou: ReactNode }) {
  const mine = useCurrentTeam();
  const listed = mine.teams.find((t) => t.id === id);
  const outside = useTeamOutsideList(id, !mine.isPending && !listed);
  const team = listed ?? (outside.open ? outside.probe.data : undefined);
  const channels = useQuery({
    queryKey: ["device-channels"],
    queryFn: ({ signal }) => listMyDeviceChannels(signal),
  });
  const [turnedOn, setTurnedOn] = useState<string | null>(null);
  const has = channels.data?.items.find((c) => c.team.id === id)?.id ?? turnedOn;

  if (mine.isPending || outside.probe.isLoading || channels.isPending) {
    return (
      <EntryFrame title="Turn the app on" why="For the whole team.">
        <Loading what="Looking for the team" />
      </EntryFrame>
    );
  }
  if (!team) {
    return (
      <EntryFrame
        title="This team isn't one of yours"
        why="It was deleted, or you are signed in as someone who isn't in it."
      >
        {notYou}
      </EntryFrame>
    );
  }
  if (has) {
    return (
      <EntryFrame
        arrived={turnedOn !== null}
        title={`The app is on for ${team.name}`}
        why="Everyone in the team can press Connect in the app now, and link their own computer."
      >
        <div className="space-y-5">
          <Button asChild className="w-full">
            <Link to="/ui/channels/$channelId" params={{ channelId: has }}>
              Give it more agents to call
            </Link>
          </Button>
          {notYou}
        </div>
      </EntryFrame>
    );
  }
  return (
    <TurnOn
      team={team}
      title={`Turn the app on for ${team.name}`}
      otherwise=""
      onTurnedOn={setTurnedOn}
      notYou={notYou}
    />
  );
}
