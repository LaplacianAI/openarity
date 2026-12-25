/**
 * What agents know of one person or bot: each line with whose word it is and
 * the chat it is used in, changed, forgotten and added to in place. Of
 * themselves anyone may see and forget it, and nothing else.
 */
import {
  type UseInfiniteQueryResult,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { CircleCheck, Pencil, Plus, Trash2 } from "lucide-react";
import { type RefObject, useId, useState } from "react";

import {
  addKnown,
  deleteKnownOfMe,
  dropKnown,
  editKnown,
  listChatsOf,
  listKnown,
  listKnownOfMe,
  restoreKnown,
} from "@/api";
import { peopleKey, readEvery } from "@/api/channels";
import { nextCursorOf } from "@/api/client";
import type { ChatPerson, KnownLine } from "@/api/types";
import { Settled, Unsettled } from "@/components/query-state";
import { EmptyState } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Textarea } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { LoadMore } from "@/components/ui-bits";
import { relativeTime } from "@/lib/format";
import { chatName, dayOf, KNOWN_MAX, NEVER_SPOKE, whoseWord } from "@/lib/people";
import { count } from "@/lib/runs";
import { sentence } from "@/lib/text";
import { cn } from "@/lib/utils";

/** Whom the sheet is about: someone, by one of their entries in the team's chats, or the reader. */
export type Whom = { personId: string; name: string } | "me";

/** The team's lines, everyone's: a change to one is read again wherever it shows. */
const knownKey = (teamId: string) => ["known", teamId] as const;

/** What the reader is doing in the sheet, one thing at a time. */
type Doing = { what: "add" } | { what: "edit" | "forget"; line: string } | null;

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
  return (
    <Settled
      query={lines}
      what={`what agents know about ${name}`}
      loading={`Loading what agents know about ${name}`}
      rows={2}
    >
      {(data) => {
        const all = data.pages.flatMap((p) => p.items);
        if (all.length === 0) {
          return doing?.what === "add" ? null : (
            <EmptyState
              title="Nothing yet"
              body={
                mine
                  ? "Agents add to this as people talk in the channels and groups you are in."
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

/** One line: read, being changed, being forgotten for good, or forgotten with a way back. */
function Line({
  teamId,
  line,
  mine,
  canWrite,
  doing,
  onDoing,
}: {
  teamId: string;
  line: KnownLine;
  mine: boolean;
  canWrite: boolean;
  doing: "edit" | "forget" | "add" | null;
  onDoing: (what: "edit" | "forget" | null) => void;
}) {
  const qc = useQueryClient();
  const [forgotten, setForgotten] = useState(false);
  // Which control was pressed, for focus to go back to however it was left:
  // Escape is the sheet's to hear, so it is told here by doing alone.
  const [back, setBack] = useState<typeof doing>(null);
  if (doing && doing !== back) setBack(doing);
  const read = () => {
    void qc.invalidateQueries({ queryKey: knownKey(teamId) });
    void qc.invalidateQueries({ queryKey: peopleKey(teamId) });
  };
  const forget = useMutation({
    mutationFn: () => (mine ? deleteKnownOfMe(teamId, line.id) : dropKnown(teamId, line.id)),
    onSuccess: () => {
      if (mine) {
        onDoing(null);
        read();
        return;
      }
      // The line stays where it was, with a way back, until the sheet is read again.
      setForgotten(true);
      void qc.invalidateQueries({ queryKey: peopleKey(teamId) });
    },
  });
  const undo = useMutation({
    mutationFn: () => restoreKnown(teamId, line.id),
    onSuccess: () => {
      setForgotten(false);
      setBack("forget");
      forget.reset();
      void qc.invalidateQueries({ queryKey: peopleKey(teamId) });
    },
  });
  const leave = () => {
    forget.reset();
    onDoing(null);
  };

  if (forgotten) {
    return (
      <div className="space-y-1 text-sm">
        <p role="status" className="flex items-center gap-2">
          <CircleCheck aria-hidden className="size-4 shrink-0 text-succeeded" />
          <span>
            Forgotten. Agents no longer see it.{" "}
            <button
              type="button"
              // biome-ignore lint/a11y/noAutofocus: the button pressed is gone, and this is its way back
              autoFocus
              disabled={undo.isPending}
              onClick={() => undo.mutate()}
              className="font-medium text-primary underline underline-offset-2 hover:no-underline disabled:opacity-50"
            >
              Undo
            </button>
          </span>
        </p>
        <Problem error={undo.error} />
      </div>
    );
  }
  if (doing === "edit") {
    return (
      <Writing
        label="What agents know"
        labelHidden
        initial={line.text}
        hint="Once you save it, agents do not change it."
        save={(text) => editKnown(teamId, line.id, text)}
        onSaved={() => {
          onDoing(null);
          read();
        }}
        onCancel={leave}
      />
    );
  }
  return (
    <div className="flex items-start gap-3">
      <div className="min-w-0 flex-1 space-y-0.5">
        <p className="text-sm break-words">{line.text}</p>
        <Source line={line} />
        {doing === "forget" ? (
          <div className="flex flex-wrap items-center gap-2 pt-2">
            <p className="mr-auto text-sm">Forget this for good? It cannot be brought back.</p>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="max-sm:h-11"
              // The button pressed is gone, and this is what it asked.
              autoFocus
              onClick={leave}
            >
              Keep it
            </Button>
            <Button
              type="button"
              variant="destructive"
              size="sm"
              className="max-sm:h-11"
              loading={forget.isPending}
              onClick={() => forget.mutate()}
            >
              Forget
            </Button>
          </div>
        ) : null}
        <Problem error={forget.error} />
      </div>
      {canWrite && doing !== "forget" ? (
        <div className="-mr-2 flex shrink-0">
          {mine ? null : (
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              className="max-sm:size-11"
              aria-label={`Edit: ${line.text}`}
              // Focus goes back to what was pressed.
              autoFocus={back === "edit"}
              onClick={() => onDoing("edit")}
            >
              <Pencil aria-hidden />
            </Button>
          )}
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            className="max-sm:size-11"
            aria-label={`Forget: ${line.text}`}
            loading={!mine && forget.isPending}
            // Focus goes back to what was pressed.
            autoFocus={back === "forget"}
            onClick={() => (mine ? onDoing("forget") : forget.mutate())}
          >
            <Trash2 aria-hidden />
          </Button>
        </div>
      ) : null}
    </div>
  );
}

/** Whose word a line is, the chat it is used in, and until when. */
function Source({ line }: { line: KnownLine }) {
  const { about } = line;
  const where = `${chatName(about)}, ${dayOf(line.created_at)}`;
  return (
    <p className="text-xs text-pretty break-words text-muted-foreground">
      {about.learned_by ? (
        <>
          {whoseWord(line)} ·{" "}
          {about.learned_in ? (
            <Link
              to="/ui/sessions/$sessionId"
              params={{ sessionId: about.learned_in }}
              className="text-primary underline underline-offset-2 hover:no-underline"
            >
              {where}
            </Link>
          ) : (
            where
          )}
        </>
      ) : (
        `${whoseWord(line)} for ${where}. Agents do not change it`
      )}
      {line.valid_until
        ? line.ended
          ? ` · Ended ${dayOf(line.valid_until)}, no longer used`
          : ` · Until ${dayOf(line.valid_until)}`
        : null}
    </p>
  );
}

function Problem({ error }: { error: Error | null }) {
  return error ? (
    <p role="alert" className="text-sm text-destructive">
      {sentence(error.message)}
    </p>
  ) : null;
}

/**
 * Something new about someone, for one chat they are in. In several, the
 * reader says which: written for the wrong one, it is read by people it was not
 * meant for, and nothing would look wrong.
 */
function AddLine({
  teamId,
  personId,
  name,
  onDone,
}: {
  teamId: string;
  personId: string;
  name: string;
  onDone: () => void;
}) {
  const qc = useQueryClient();
  const chats = useQuery({
    queryKey: ["chats-of", teamId, personId],
    queryFn: () => readEvery<ChatPerson>((c) => listChatsOf(teamId, personId, c)),
  });
  const [picked, setPicked] = useState("");
  const id = useId();
  if (!chats.data) {
    return (
      <div className="border-t border-rule pt-4">
        <Unsettled
          query={chats}
          what={`the chats ${name} is in`}
          loading="Loading their chats"
          rows={1}
        />
      </div>
    );
  }
  // Nothing more is written of someone where they no longer are.
  const inNow = chats.data.items
    .filter((c) => !c.left)
    .sort((a, b) => (b.last_wrote_at ?? "").localeCompare(a.last_wrote_at ?? ""));
  const [only] = inNow;
  if (!only) {
    return (
      <div className="flex flex-wrap items-center justify-between gap-3 border-t border-rule pt-4">
        <p className="text-sm text-muted-foreground">
          {name} is in none of the team's chats now, so there is nowhere to use it.
        </p>
        <Button type="button" variant="outline" size="sm" onClick={onDone}>
          Close
        </Button>
      </div>
    );
  }
  const many = inNow.length > 1;
  const where = many ? inNow.find((c) => c.person_id === picked) : only;
  const channels = new Set(inNow.map((c) => c.channel_id)).size > 1;
  const called = (c: ChatPerson) => (channels && c.chat ? `${c.chat} · ${c.channel}` : chatName(c));
  return (
    <div className="border-t border-rule pt-4">
      <Writing
        label={`What ${name} does, or how to work with them`}
        initial=""
        hint={
          many
            ? "Agents do not change what you write."
            : `Agents use it only in ${called(only)}, where ${name} is, and do not change it.`
        }
        ready={where !== undefined}
        save={(text) => addKnown(teamId, (where ?? only).person_id, text)}
        onSaved={() => {
          void qc.invalidateQueries({ queryKey: knownKey(teamId) });
          void qc.invalidateQueries({ queryKey: peopleKey(teamId) });
          onDone();
        }}
        onCancel={onDone}
      >
        {many ? (
          <Field label="Where agents may use it" htmlFor={id}>
            <Select value={picked} onValueChange={setPicked}>
              <SelectTrigger id={id} className="w-full max-sm:h-11">
                <SelectValue placeholder="Choose a channel or group">
                  {where ? called(where) : null}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                {inNow.map((c) => (
                  <SelectItem key={c.person_id} value={c.person_id} className="max-sm:py-3">
                    {called(c)}
                    <span className="text-xs text-muted-foreground">
                      {c.last_wrote_at
                        ? `spoke ${relativeTime(c.last_wrote_at)}`
                        : NEVER_SPOKE.toLowerCase()}
                    </span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        ) : null}
      </Writing>
    </div>
  );
}

/** A line being written, new or changed, with what the brain refused in it. */
function Writing({
  label,
  labelHidden = false,
  initial,
  hint,
  ready = true,
  save,
  onSaved,
  onCancel,
  children,
}: {
  label: string;
  labelHidden?: boolean;
  initial: string;
  hint: string;
  /** Whether the rest of it, in children, is chosen. */
  ready?: boolean;
  save: (text: string) => Promise<void>;
  onSaved: () => void;
  onCancel: () => void;
  children?: React.ReactNode;
}) {
  const [text, setText] = useState(initial);
  const id = useId();
  const saving = useMutation({ mutationFn: save, onSuccess: onSaved });
  const typed = text.trim();
  const long = [...typed].length;
  const canSave = ready && typed !== "" && typed !== initial && long <= KNOWN_MAX;
  const box = (
    <Textarea
      id={id}
      rows={2}
      value={text}
      aria-label={labelHidden ? label : undefined}
      aria-describedby={`${id}-more`}
      aria-invalid={long > KNOWN_MAX || saving.isError || undefined}
      // It opens because someone asked to write.
      autoFocus
      onFocus={(e) => e.currentTarget.setSelectionRange(text.length, text.length)}
      onChange={(e) => {
        setText(e.target.value);
        saving.reset();
      }}
    />
  );
  return (
    <form
      noValidate
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (canSave && !saving.isPending) saving.mutate(typed);
      }}
    >
      <div className="space-y-1.5">
        {labelHidden ? (
          box
        ) : (
          <Field label={label} htmlFor={id}>
            {box}
          </Field>
        )}
        <div id={`${id}-more`} className="flex items-baseline justify-between gap-3">
          <p className="text-xs text-muted-foreground">{hint}</p>
          {long > KNOWN_MAX - 40 ? (
            <span
              className={cn(
                "shrink-0 text-xs tabular-nums",
                long > KNOWN_MAX ? "text-destructive" : "text-muted-foreground",
              )}
            >
              {long} of {KNOWN_MAX}
            </span>
          ) : null}
        </div>
        <Problem error={saving.error} />
      </div>
      {children}
      <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
        <Button type="button" variant="outline" className="max-sm:h-11" onClick={onCancel}>
          Cancel
        </Button>
        <Button
          type="submit"
          className="max-sm:h-11"
          disabled={!canSave}
          loading={saving.isPending}
        >
          Save
        </Button>
      </div>
    </form>
  );
}
