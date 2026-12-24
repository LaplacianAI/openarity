import { createFileRoute, useRouter } from "@tanstack/react-router";
import { type ReactNode, useState, useSyncExternalStore } from "react";

import { useMyDeviceChannels } from "@/api/channels";
import { letSomeoneElseIn } from "@/api/oidc";
import { isTeamId, useMemberTeams, useToken, useWhoami } from "@/api/session";
import { setSession } from "@/api/token";
import { EntryFrame } from "@/components/entry-frame";
import { Choose } from "@/components/link/choose";
import { FromAMember } from "@/components/link/from-a-member";
import { Reading, TeamSelect } from "@/components/link/parts";
import { TurnOn } from "@/components/link/turn-on";
import { SignIn } from "@/components/sign-in";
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
        title={`Sign in to link this ${deviceWord(ask.platform)}`}
        why="Then one press links it to your team."
      />
    ) : (
      <SignIn auto title="Sign in to turn the app on" why="For the whole team." />
    );
  }
  const notYou = (
    <NotYou
      onLeave={() => {
        letSomeoneElseIn();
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
  // Turned on here, and the list that says so could not be read: there is a team
  // to link to, and no name for it yet.
  const unread = turnedOn && channels.isError && channels.data?.items.length === 0;
  if (channels.data === undefined || unread) {
    return (
      <Reading
        title={`Link this ${word}`}
        why={unread ? "The app is on for your team now." : ask.name}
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
