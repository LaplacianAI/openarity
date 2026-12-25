import { type InfiniteData, useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { CircleCheck, Pencil, Trash2 } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { deleteKnownOfMe, dropKnown, editKnown, restoreKnown } from "@/api";
import { knownKey, peopleKey } from "@/api/channels";
import { ApiError } from "@/api/client";
import type { KnownLine, Page } from "@/api/types";
import { Problem, Writing } from "@/components/known-writing";
import { Button } from "@/components/ui/button";
import { chatName, dayOf, whoseWord } from "@/lib/people";

/** Said when a line was changed or forgotten by someone else while the reader was at it. */
export const LINE_GONE = "That line has changed or gone since. This is what agents know now.";

/** One line of what agents know: read, being changed, being forgotten for good, or forgotten with a way back. */
export function Line({
  teamId,
  line,
  mine,
  canWrite,
  forgotten,
  onForgotten,
  doing,
  elsewhere,
  onDoing,
  onSaved,
  onGone,
}: {
  teamId: string;
  line: KnownLine;
  mine: boolean;
  canWrite: boolean;
  /** Forgotten here, and kept in its place for as long as the sheet is open. */
  forgotten: boolean;
  onForgotten: (is: boolean) => void;
  doing: "edit" | "forget" | "add" | null;
  /** Something is being done elsewhere in the sheet: the focus is there, and is left there. */
  elsewhere: boolean;
  onDoing: (what: "edit" | "forget" | null) => void;
  /** What was being written of it is saved, as a new line in its place, maybe after something else was begun. */
  onSaved: (as: string) => void;
  /** It is no longer there to change, whatever was being done to it. */
  onGone: () => void;
}) {
  const qc = useQueryClient();
  // Which control was pressed, for focus to go back to however it was left:
  // Escape is the sheet's to hear, so it is told here by doing alone.
  const [back, setBack] = useState<typeof doing>(null);
  if (doing && doing !== back) setBack(doing);
  const read = () => {
    void qc.invalidateQueries({ queryKey: peopleKey(teamId) });
    void qc.invalidateQueries({ queryKey: knownKey(teamId) });
  };
  // Out of what was read, at once: a page read on top of those before, as
  // "Load more" does, would otherwise have it still listed, as brought back.
  const drop = () =>
    qc.setQueriesData<InfiniteData<Page<KnownLine>>>(
      { queryKey: knownKey(teamId) },
      (held) =>
        held && {
          ...held,
          pages: held.pages.map((p) => ({ ...p, items: p.items.filter((l) => l.id !== line.id) })),
        },
    );
  const forget = useMutation({
    mutationFn: () => (mine ? deleteKnownOfMe(teamId, line.id) : dropKnown(teamId, line.id)),
    onSuccess: () => {
      onGone();
      if (!mine) onForgotten(true);
      drop();
      read();
    },
    onError: (e) => {
      // Changed, or forgotten, by someone else since it was read.
      if (!(e instanceof ApiError) || (e.status !== 404 && e.status !== 409)) return;
      forget.reset();
      onGone();
      read();
      toast.info(LINE_GONE);
    },
  });
  const undo = useMutation({
    mutationFn: () => restoreKnown(teamId, line.id),
    onSuccess: () => {
      setBack("forget");
      forget.reset();
      onForgotten(false);
      // A read since it was forgotten left it out.
      read();
    },
  });
  // One that ended has no Undo, so it asks first, as one's own does.
  const asks = mine || line.ended;
  const leave = () => {
    forget.reset();
    onDoing(null);
  };

  if (forgotten) {
    return (
      <div className="space-y-1 text-sm">
        <p role="status" className="flex items-center gap-2">
          <CircleCheck aria-hidden className="size-4 shrink-0 text-succeeded" />
          {line.ended ? (
            "Forgotten."
          ) : (
            <span>
              Forgotten. Agents no longer see it.{" "}
              <button
                type="button"
                // biome-ignore lint/a11y/noAutofocus: the button pressed is gone, and this is its way back
                autoFocus={!elsewhere}
                // Brought back by someone else while it has the focus, the line
                // takes it, as it does when this is pressed.
                onFocus={() => setBack("forget")}
                onBlur={() => setBack(null)}
                disabled={undo.isPending}
                onClick={() => undo.mutate()}
                className="font-medium text-primary underline underline-offset-2 hover:no-underline disabled:opacity-50"
              >
                Undo
              </button>
            </span>
          )}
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
        onSaved={({ id }) => {
          onSaved(id);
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
            <p className="mr-auto text-sm">
              {mine
                ? "Forget this for good? It cannot be brought back."
                : "Forget this? It has ended, so there is no Undo."}
            </p>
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
              autoFocus={back === "edit" && !elsewhere}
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
            loading={!asks && forget.isPending}
            // Focus goes back to what was pressed.
            autoFocus={back === "forget" && !elsewhere}
            onClick={() => (asks ? onDoing("forget") : forget.mutate())}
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
