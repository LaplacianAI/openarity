/**
 * What agents know of one person or bot: each line with whose word it is and
 * the chat it is used in, changed, forgotten and added to in place. Of
 * themselves anyone may see and forget it, and nothing else.
 */
import { useInfiniteQuery, useIsMutating } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { type Dispatch, type RefObject, type SetStateAction, useEffect, useState } from "react";
import { toast } from "sonner";

import { listKnown, listKnownOfMe } from "@/api";
import { knownKey, savingKey } from "@/api/channels";
import { nextCursorOf } from "@/api/client";
import type { KnownLine } from "@/api/types";
import { LINE_GONE, Line } from "@/components/known-line";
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

/** What the reader is doing in the sheet, one thing at a time; a line by the id it was first read with. */
type Doing = { what: "add" } | { what: "edit" | "forget"; line: string } | null;

/** A line forgotten in the sheet, and whether it was brought back in it since. */
type Kept = { line: KnownLine; back: boolean };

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
  onDoing: Dispatch<SetStateAction<Doing>>;
}) {
  const mine = whom === "me";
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
        whom={whom}
        canWrite={mine || canWrite}
        doing={doing}
        onDoing={onDoing}
      />
      {mayAdd && doing?.what === "add" ? (
        <AddLine
          teamId={teamId}
          personId={whom.personId}
          name={whom.name}
          onDone={() => onDoing((was) => (was === doing ? null : was))}
        />
      ) : null}
      {mayAdd && doing?.what !== "add" ? (
        <SheetFooter>
          <Button
            type="button"
            variant="outline"
            className="max-sm:h-11"
            autoFocus={added && !doing}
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
  whom,
  canWrite,
  doing,
  onDoing,
}: {
  teamId: string;
  whom: Whom;
  canWrite: boolean;
  doing: Doing;
  onDoing: Dispatch<SetStateAction<Doing>>;
}) {
  const mine = whom === "me";
  const name = mine ? "you" : whom.name;
  const lines = useInfiniteQuery({
    queryKey: [...knownKey(teamId), mine ? "me" : whom.personId],
    queryFn: ({ pageParam }) =>
      mine ? listKnownOfMe(teamId, pageParam) : listKnown(teamId, whom.personId, pageParam),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
    // Opened again, it is read again: a line forgotten here is not shown first.
    gcTime: 0,
  });
  // Lines forgotten here stay where they were, each with its way back, though
  // another change has the list read again without them. Forgetting one takes
  // it off the list, so one the list has again was brought back, here or by
  // someone else, and is a line like any other.
  const [kept, setKept] = useState<Kept[]>([]);
  const [said, setSaid] = useState("");
  const listed = new Set(lines.data?.pages.flatMap((p) => p.items.map((l) => l.id)));
  const again = kept.filter((k) => listed.has(k.line.id));
  if (again.length > 0) {
    setKept(kept.filter((k) => !again.includes(k)));
    // Pressing Undo is told by the line itself; this one changed unasked.
    const others = again.filter((k) => !k.back).map((k) => k.line.text);
    if (others.length > 0) setSaid(`Brought back since: ${others.join("; ")}`);
  }
  // Saving a line puts a new one in its place. It goes by the id it was first
  // read with, so what is begun on it before the list is read again stays.
  const [first, setFirst] = useState<Record<string, string>>({});
  const idOf = (line: KnownLine) => first[line.id] ?? line.id;
  // What each line saved is called now, until the list shows it.
  const [next, setNext] = useState<Record<string, string>>({});
  const at = doing && "line" in doing ? doing.line : null;
  const found =
    at !== null && lines.data !== undefined
      ? withKept(
          lines.data.pages.flatMap((p) => p.items),
          kept.map((k) => k.line),
        ).find((l) => idOf(l) === at)
      : undefined;
  // The list may show what a save made before the save itself has answered:
  // until it has, the line is not gone, and stays with what is being written.
  const saving = useIsMutating({ mutationKey: savingKey(teamId, at) }) > 0;
  // The last list that had the line, to tell what that save has added since.
  const [last, setLast] = useState<{ line: KnownLine; of: unknown; with: Set<string> } | null>(
    null,
  );
  if (found && (found !== last?.line || lines.data !== last.of))
    setLast({ line: found, of: lines.data, with: listed });
  const missing = at !== null && lines.data !== undefined && !found;
  const held = missing && saving && last && idOf(last.line) === at ? last : null;
  const gone = missing && !saving;
  useEffect(() => {
    if (!gone) return;
    onDoing(null);
    toast.info(LINE_GONE);
  }, [gone, onDoing]);
  return (
    <Settled
      query={lines}
      what={`what agents know about ${name}`}
      loading={`Loading what agents know about ${name}`}
      rows={2}
    >
      {(data) => {
        const all = withKept(
          // What was saved is not shown twice: it is this line until the save answers.
          data.pages.flatMap((p) => p.items).filter((l) => !held || held.with.has(l.id)),
          [...kept.map((k) => k.line), ...(held ? [held.line] : [])],
        );
        // With more to load, the way to it stays though those read are all forgotten.
        if (all.length === 0 && !lines.hasNextPage) {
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
            <p role="status" className="sr-only">
              {said}
            </p>
            <ul aria-label={`What agents know about ${name}`} className="divide-y divide-rule">
              {all.map((line) => (
                <li key={idOf(line)} className="py-3 first:pt-0">
                  <Line
                    teamId={teamId}
                    line={line}
                    now={next[line.id] ?? line.id}
                    saving={savingKey(teamId, idOf(line))}
                    mine={mine}
                    canWrite={canWrite}
                    forgotten={kept.some((k) => k.line.id === line.id && !k.back)}
                    onForgotten={(is) =>
                      setKept((was) => [
                        ...was.filter((k) => k.line.id !== line.id),
                        { line, back: !is },
                      ])
                    }
                    doing={at === idOf(line) && doing ? doing.what : null}
                    elsewhere={doing !== null && at !== idOf(line)}
                    onDoing={(what) => onDoing(what ? { what, line: idOf(line) } : null)}
                    // Only what was saved, or was of this line: another may be
                    // being written by the time the brain answers.
                    onSaved={(as) => {
                      setFirst((was) => ({ ...was, [as]: idOf(line) }));
                      setNext((was) => ({ ...was, [line.id]: as }));
                      onDoing((was) => (was === doing ? null : was));
                    }}
                    onGone={() =>
                      onDoing((was) =>
                        was && "line" in was && was.line === idOf(line) ? null : was,
                      )
                    }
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

/** The lines read, newest first as the brain orders them, with those kept that a later read left out. */
function withKept(read: KnownLine[], kept: KnownLine[]): KnownLine[] {
  const out = kept.filter((k) => !read.some((l) => l.id === k.id));
  if (out.length === 0) return read;
  return [...read, ...out].sort(
    (a, b) => Date.parse(b.created_at) - Date.parse(a.created_at) || (a.id < b.id ? 1 : -1),
  );
}
