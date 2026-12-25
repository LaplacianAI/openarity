/**
 * What agents know of one person or bot: each line with whose word it is and
 * the chat it is used in, changed, forgotten and added to in place. Of
 * themselves anyone may see and forget it, and nothing else.
 */
import { type UseInfiniteQueryResult, useInfiniteQuery } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { type RefObject, useState } from "react";

import { listKnown, listKnownOfMe } from "@/api";
import { knownKey } from "@/api/channels";
import { nextCursorOf } from "@/api/client";
import type { KnownLine } from "@/api/types";
import { Line } from "@/components/known-line";
import { AddLine } from "@/components/known-writing";
import { Settled } from "@/components/query-state";
import { EmptyState } from "@/components/states";
import { Button } from "@/components/ui/button";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { LoadMore } from "@/components/ui-bits";
import { count } from "@/lib/runs";

/** Whom the sheet is about: someone, by one of their entries in the team's chats, or the reader. */
export type Whom = { personId: string; name: string } | "me";

/** What the reader is doing in the sheet, one thing at a time. */
type Doing = { what: "add" } | { what: "edit" | "forget"; line: string } | null;

/** A line forgotten in the sheet, when, and whether it was brought back in it since. */
type Kept = { line: KnownLine; back: boolean; at: number };

export function WhatAgentsKnow({
  teamId,
  whom,
  canWrite = false,
  onClose,
  opener,
}: {
  teamId: string;
  /** Null closes it. */
  whom: Whom | null;
  /** memory:write, for changing what is known of someone else. */
  canWrite?: boolean;
  onClose: () => void;
  /** What opened the menu this came from, if one did: focus goes back there. */
  opener?: RefObject<HTMLElement | null>;
}) {
  // Whom it was about stays shown while it slides away.
  const [shown, setShown] = useState(whom);
  if (whom && whom !== shown) setShown(whom);
  const [doing, setDoing] = useState<Doing>(null);
  const close = () => {
    setDoing(null);
    onClose();
  };
  return (
    <Sheet open={whom !== null} onOpenChange={(o) => (o ? null : close())}>
      <SheetContent
        onCloseAutoFocus={(e) => {
          if (!opener) return;
          e.preventDefault();
          opener.current?.focus();
        }}
        // Escape leaves what is being written, not the sheet with it.
        onEscapeKeyDown={(e) => {
          if (!doing) return;
          e.preventDefault();
          setDoing(null);
        }}
        // Nor does a press beside it, which is easily a slip, lose the words.
        onInteractOutside={(e) => {
          if (doing && doing.what !== "forget") e.preventDefault();
        }}
      >
        {shown ? (
          <Known
            key={shown === "me" ? "me" : shown.personId}
            teamId={teamId}
            whom={shown}
            canWrite={canWrite}
            doing={doing}
            onDoing={setDoing}
          />
        ) : null}
      </SheetContent>
    </Sheet>
  );
}

function Known({
  teamId,
  whom,
  canWrite,
  doing,
  onDoing,
}: {
  teamId: string;
  whom: Whom;
  canWrite: boolean;
  doing: Doing;
  onDoing: (d: Doing) => void;
}) {
  const mine = whom === "me";
  const lines = useInfiniteQuery({
    queryKey: [...knownKey(teamId), mine ? "me" : whom.personId],
    queryFn: ({ pageParam }) =>
      mine ? listKnownOfMe(teamId, pageParam) : listKnown(teamId, whom.personId, pageParam),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
    // Opened again, it is read again: a line forgotten here is not shown first.
    gcTime: 0,
  });
  const name = mine ? "you" : whom.name;
  const mayAdd = !mine && canWrite;
  // Back from adding, focus goes to what opened it.
  const [added, setAdded] = useState(false);
  if (doing?.what === "add" && !added) setAdded(true);
  return (
    <>
      <SheetHeader>
        <SheetTitle className="break-words">What agents know about {name}</SheetTitle>
        <SheetDescription>
          Each line is used only in the channel or group it came from.
          {mine ? " Forget one and it is deleted for good." : null}
        </SheetDescription>
      </SheetHeader>
      <Lines
        teamId={teamId}
        lines={lines}
        mine={mine}
        name={name}
        canWrite={mine || canWrite}
        doing={doing}
        onDoing={onDoing}
      />
      {mayAdd && doing?.what === "add" ? (
        <AddLine
          teamId={teamId}
          personId={whom.personId}
          name={whom.name}
          onDone={() => onDoing(null)}
        />
      ) : null}
      {mayAdd && doing?.what !== "add" ? (
        <SheetFooter>
          <Button
            type="button"
            variant="outline"
            className="max-sm:h-11"
            autoFocus={added}
            onClick={() => onDoing({ what: "add" })}
          >
            <Plus aria-hidden />
            Add something
          </Button>
        </SheetFooter>
      ) : null}
    </>
  );
}

function Lines({
  teamId,
  lines,
  mine,
  name,
  canWrite,
  doing,
  onDoing,
}: {
  teamId: string;
  lines: UseInfiniteQueryResult<{ pages: { items: KnownLine[]; next_cursor?: string }[] }>;
  mine: boolean;
  name: string;
  canWrite: boolean;
  doing: Doing;
  onDoing: (d: Doing) => void;
}) {
  // Lines forgotten here stay where they were, each with its way back, though
  // another change has the list read again without them. One the list has again
  // was brought back, here or by someone else, and is a line like any other.
  const [kept, setKept] = useState<Kept[]>([]);
  const listed = new Set(lines.data?.pages.flatMap((p) => p.items.map((l) => l.id)));
  const again = (k: Kept) => listed.has(k.line.id) && (k.back || lines.dataUpdatedAt > k.at);
  if (kept.some(again)) setKept(kept.filter((k) => !again(k)));
  return (
    <Settled
      query={lines}
      what={`what agents know about ${name}`}
      loading={`Loading what agents know about ${name}`}
      rows={2}
    >
      {(data) => {
        const all = withKept(
          data.pages.flatMap((p) => p.items),
          kept,
        );
        if (all.length === 0) {
          return doing?.what === "add" ? null : (
            <EmptyState
              title="Nothing yet"
              body={
                mine
                  ? "Agents add to this as people talk in the channels and groups you are in, once your account there is let in as you. If you write there and this stays empty, ask an admin to check that."
                  : `Agents add to this as people talk.${canWrite ? " You can write something yourself." : ""}`
              }
            />
          );
        }
        return (
          <div>
            <ul aria-label={`What agents know about ${name}`} className="divide-y divide-rule">
              {all.map((line) => (
                <li key={line.id} className="py-3 first:pt-0">
                  <Line
                    teamId={teamId}
                    line={line}
                    mine={mine}
                    canWrite={canWrite}
                    forgotten={kept.some((k) => k.line.id === line.id && !k.back)}
                    onForgotten={(is) =>
                      setKept((was) => [
                        ...was.filter((k) => k.line.id !== line.id),
                        { line, back: !is, at: Date.now() },
                      ])
                    }
                    doing={doing && "line" in doing && doing.line === line.id ? doing.what : null}
                    onDoing={(what) => onDoing(what ? { what, line: line.id } : null)}
                  />
                </li>
              ))}
            </ul>
            {lines.hasNextPage ? (
              <LoadMore
                hasMore
                loading={lines.isFetchingNextPage}
                onClick={() => void lines.fetchNextPage()}
                loadedLabel={count(all.length, "line", "lines")}
              />
            ) : null}
          </div>
        );
      }}
    </Settled>
  );
}

/** The lines read, newest first as they are, with those kept that a later read left out. */
function withKept(read: KnownLine[], kept: Kept[]): KnownLine[] {
  const out = kept.map((k) => k.line).filter((k) => !read.some((l) => l.id === k.id));
  if (out.length === 0) return read;
  return [...read, ...out].sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at));
}
