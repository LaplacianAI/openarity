import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { CircleCheck, Pencil, Trash2 } from "lucide-react";
import { useState } from "react";

import { deleteKnownOfMe, dropKnown, editKnown, restoreKnown } from "@/api";
import { knownKey, peopleKey } from "@/api/channels";
import type { KnownLine } from "@/api/types";
import { Problem, Writing } from "@/components/known-writing";
import { Button } from "@/components/ui/button";
import { chatName, dayOf, whoseWord } from "@/lib/people";

/** One line of what agents know: read, being changed, being forgotten for good, or forgotten with a way back. */
export function Line({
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
      if (asks) {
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
  // One that ended can't be brought back, so it asks first, as one's own does.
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
            loading={!asks && forget.isPending}
            // Focus goes back to what was pressed.
            autoFocus={back === "forget"}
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
