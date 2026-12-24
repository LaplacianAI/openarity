import { createFileRoute, Link, useRouter } from "@tanstack/react-router";
import { type ReactNode, useState, useSyncExternalStore } from "react";

import { useMyDeviceChannels, useTeamChannels } from "@/api/channels";
import { useLinkedTeam } from "@/api/linked-team";
import { usePermissions } from "@/api/permissions";
import {
  isTeamId,
  useCurrentTeam,
  useMemberTeams,
  useTeamOutsideList,
  useToken,
  useWhoami,
} from "@/api/session";
import { setSession } from "@/api/token";
import { EntryFrame } from "@/components/entry-frame";
import { Choose } from "@/components/link/choose";
import { Loading, TeamSelect } from "@/components/link/parts";
import { CHANNEL_WRITE, TurnOn } from "@/components/link/turn-on";
import { SignIn } from "@/components/sign-in";
import { ErrorState } from "@/components/states";
import { Button } from "@/components/ui/button";
import { DEVICE } from "@/lib/channels";
import { appAddress, deviceWord, type LinkAsk, linkAsk } from "@/lib/link";

export const Route = createFileRoute("/ui/link")({ component: LinkPage });

/** What the address asks, as it was written: the router reads a Mac called "1.50" as a number. */
function useAsked(): URLSearchParams {
  const { history } = useRouter();
  return new URLSearchParams(
    useSyncExternalStore(history.subscribe, () => history.location.search),
  );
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
  const asked = useAsked();
  const token = useToken();
  const [afresh, setAfresh] = useState(false);
  const ask = linkAsk(asked);
  const teamId = asked.get("team") ?? "";

  if (!ask && !isTeamId(teamId)) {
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
  return ask ? <LinkThis ask={ask} notYou={notYou} /> : <FromAMember id={teamId} notYou={notYou} />;
}

/** Who is signed in, and the way for someone else to be, on this page alone. */
function NotYou({ onLeave }: { onLeave: () => void }) {
  const { account } = useWhoami();
  return (
    <p className="text-xs text-muted-foreground">
      {account ? (
        <>
          Signed in as <span className="break-all text-foreground">{account}</span>.{" "}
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

/** A read, as far as a page that waits for it has to know it. */
type Read = { isError: boolean; isFetching: boolean; error: unknown; refetch: () => unknown };

/** The page while what it is about is read, or could not be. */
function Reading({
  title,
  why,
  what,
  read,
  notYou,
}: {
  title: string;
  why: string;
  /** What is read, as a phrase: "your teams". */
  what: string;
  read: Read;
  notYou: ReactNode;
}) {
  return (
    <EntryFrame title={title} why={why}>
      {read.isError ? (
        <ErrorState
          what={what}
          error={read.error}
          onRetry={() => void read.refetch()}
          retrying={read.isFetching}
        />
      ) : (
        <Loading what={`Looking for ${what}`} />
      )}
      {notYou}
    </EntryFrame>
  );
}

/** A computer to link: to one team, one of several, or none that has the app yet. */
function LinkThis({ ask, notYou }: { ask: LinkAsk; notYou: ReactNode }) {
  const [left, setLeft] = useState<"linked" | "cancelled" | "before" | null>(() =>
    answered.is(ask.state) ? "before" : null,
  );
  const [turnedOn, setTurnedOn] = useState(false);
  const channels = useMyDeviceChannels();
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
      <Reading
        title={`Link this ${word}`}
        why={ask.name}
        what="your teams"
        read={channels}
        notYou={notYou}
      />
    );
  }
  const cancel = () => setLeft("cancelled");
  return channels.data.items.length > 0 ? (
    <Choose
      ask={ask}
      items={channels.data.items}
      arrived={turnedOn}
      onLinked={(pass) => {
        answered.set(ask.state);
        setLeft("linked");
        window.location.assign(appAddress(ask.port, pass, ask.state));
      }}
      onCancel={cancel}
      notYou={notYou}
    />
  ) : (
    <NotOnYet ask={ask} onCancel={cancel} onTurnedOn={() => setTurnedOn(true)} notYou={notYou} />
  );
}

/** None of their teams has the app: an admin of one turns it on here, and anyone else gets a link for theirs. */
function NotOnYet({
  ask,
  onCancel,
  onTurnedOn,
  notYou,
}: {
  ask: LinkAsk;
  onCancel: () => void;
  onTurnedOn: () => void;
  notYou: ReactNode;
}) {
  const teams = useMemberTeams();
  const [picked, setPicked] = useState<string | null>(null);

  if (teams.data === undefined) {
    return (
      <Reading
        title={`Link this ${deviceWord(ask.platform)}`}
        why={ask.name}
        what="your teams"
        read={teams}
        notYou={notYou}
      />
    );
  }
  const team = teams.data.find((t) => t.id === picked) ?? teams.data[0];
  if (!team) {
    return (
      <EntryFrame
        title="You are in no team yet"
        why="Ask an admin of your team to add you. Then press Connect in the app again."
      >
        {notYou}
      </EntryFrame>
    );
  }
  const several = teams.data.length > 1;
  return (
    <TurnOn
      key={team.id}
      team={team}
      title={
        several
          ? "None of your teams has turned the app on yet"
          : `${team.name} hasn't turned the app on yet`
      }
      otherwise="Then press Connect in the app again."
      picker={
        several ? <TeamSelect teams={teams.data} value={team.id} onChange={setPicked} /> : null
      }
      onCancel={onCancel}
      onTurnedOn={onTurnedOn}
      notYou={notYou}
    />
  );
}

/** The link a member copied for their admin: turning the app on for that team, with no computer to link. */
function FromAMember({ id, notYou }: { id: string; notYou: ReactNode }) {
  // It becomes the team that is open, as this page leads to one about its channel.
  const linked = useLinkedTeam(id, () => {});
  const open = linked.status === "open";
  const listed = useCurrentTeam().teams.find((t) => t.id === id);
  const outside = useTeamOutsideList(id, open && !listed);
  const team = listed ?? outside.probe.data;
  const perms = usePermissions(open ? id : null);

  // A super admin may not be in it, and their own teams' channels say nothing of it.
  const member = useMemberTeams();
  const joined = member.data?.some((t) => t.id === id);
  const own = useMyDeviceChannels();
  const all = useTeamChannels(id, open && joined === false);
  const [turnedOn, setTurnedOn] = useState<string | null>(null);
  const has =
    turnedOn ??
    (joined
      ? own.data?.items.find((c) => c.team.id === id)?.id
      : all.data?.items.find((c) => c.provider === DEVICE)?.id);

  const reading = { title: "Turn the app on", why: "For the whole team.", notYou };
  if (linked.status === "elsewhere") {
    return (
      <EntryFrame
        title="This team isn't one of yours"
        why="It was deleted, or you are signed in as someone who isn't in it."
      >
        {notYou}
      </EntryFrame>
    );
  }
  if (linked.status === "failed") {
    const read = { isError: true, isFetching: false, error: linked.error, refetch: linked.retry };
    return <Reading {...reading} what={linked.what} read={read} />;
  }
  const channels = joined === false ? all : own;
  for (const read of [member, channels]) {
    if (read.data === undefined) return <Reading {...reading} what="the team's app" read={read} />;
  }
  if (!team || !open || perms.isPending) {
    return <Reading {...reading} what="the team" read={outside.probe} />;
  }
  if (!has) {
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
  return (
    <EntryFrame
      arrived={turnedOn !== null}
      title={`The app is on for ${team.name}`}
      why={
        joined
          ? "Everyone in the team can press Connect in the app now, and link their own computer."
          : "Its members can press Connect in the app now, and link their own computer. You aren't one of them, so you can't link yours to it."
      }
    >
      <div className="space-y-5">
        {perms.can(CHANNEL_WRITE) ? (
          <Button asChild className="w-full">
            <Link to="/ui/channels/$channelId" params={{ channelId: has }}>
              Give it more agents to call
            </Link>
          </Button>
        ) : (
          <p role="note" className="text-sm text-muted-foreground">
            Giving it more agents to call needs{" "}
            <span className="font-mono text-xs">{CHANNEL_WRITE}</span>: ask an admin of the team.
          </p>
        )}
        {notYou}
      </div>
    </EntryFrame>
  );
}
