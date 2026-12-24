/** Choosing the team a computer is linked to, and the one press that links it. */
import { useMutation } from "@tanstack/react-query";
import { Laptop, Lock, LogOut, type LucideIcon, MessageCircle } from "lucide-react";
import { type ReactNode, useState } from "react";

import { linkDevice } from "@/api";
import { RUN_WRITE } from "@/api/permissions";
import { useMemberTeams } from "@/api/session";
import type { DeviceChannel } from "@/api/types";
import { EntryFrame } from "@/components/entry-frame";
import { TeamSelect } from "@/components/link/parts";
import { Button } from "@/components/ui/button";
import { deviceWord, type LinkAsk, whoAnswers } from "@/lib/link";

/** The one press, and what it means, said before it. */
export function Choose({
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
  onLinked: (pass: string) => void;
  onCancel: () => void;
  notYou: ReactNode;
}) {
  const member = useMemberTeams();
  // The first they may link to, so that the page opens on something to press.
  const [chosen, setChosen] = useState(() => items.find((c) => c.may_link)?.id ?? null);
  const channel = items.find((c) => c.id === chosen) ?? (items[0] as DeviceChannel);
  const word = deviceWord(ask.platform);
  const without = (member.data ?? [])
    .filter((t) => !items.some((c) => c.team.id === t.id))
    .map((t) => t.name);

  const link = useMutation({
    mutationFn: () =>
      linkDevice(channel.team.id, channel.id, {
        name: ask.name,
        platform: ask.platform,
        challenge: ask.challenge,
      }),
  });
  // Told to the press, and not to the link: once they cancel, pick another team
  // or leave as someone else, there is no press to tell. Its pass goes nowhere,
  // and without it nothing is linked.
  const press = () => link.mutate(undefined, { onSuccess: ({ pass }) => onLinked(pass) });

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
            Linking needs <span className="font-mono text-xs">{RUN_WRITE}</span>: ask an admin of
            the team.
          </p>
        )}
        <div className="flex gap-2">
          <Button className="flex-1" disabled={!channel.may_link || link.isPending} onClick={press}>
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
