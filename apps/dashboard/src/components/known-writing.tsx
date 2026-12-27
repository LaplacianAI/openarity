/** Writing a line of what agents know of someone: a new one, or one changed. */
import { useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";

import { addKnown, listChatsOf } from "@/api";
import { knownKey, peopleKey, readEvery } from "@/api/channels";
import type { ChatPerson } from "@/api/types";
import { Unsettled } from "@/components/query-state";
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
import { relativeTime } from "@/lib/format";
import { chatName, KNOWN_MAX, NEVER_SPOKE } from "@/lib/people";
import { sentence } from "@/lib/text";
import { cn } from "@/lib/utils";

/**
 * Something new about someone, for one chat they are in. In several, the
 * reader says which: written for the wrong one, it is read by people it was not
 * meant for, and nothing would look wrong.
 */
export function AddLine({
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
export function Writing<T>({
  label,
  labelHidden = false,
  initial,
  hint,
  ready = true,
  saving: key,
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
  /**
   * Where its saves are told of: opened again while one is on its way, it
   * saves nothing more until that has landed, as the line it is of is then
   * another.
   */
  saving?: readonly unknown[];
  save: (text: string) => Promise<T>;
  onSaved: (saved: T) => void;
  onCancel: () => void;
  children?: React.ReactNode;
}) {
  // Until something is typed it is what the line says now, which a change
  // saved before this was opened may still be on its way to.
  const [changed, setText] = useState<string | null>(null);
  const text = changed ?? initial;
  const id = useId();
  const saving = useMutation({
    mutationKey: key,
    mutationFn: save,
    onSuccess: (saved) => onSaved(saved),
  });
  const onItsWay = useIsMutating({ mutationKey: key ?? [id] }) > 0 || saving.isPending;
  // One from before this was opened: Save waits for it, and says why.
  const earlier = onItsWay && !saving.isPending;
  const [waited] = useState(earlier);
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
        if (canSave && !onItsWay) saving.mutate(typed);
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
          <p className="text-xs text-muted-foreground">
            {earlier ? "Your last change is still being saved. Save this one after it." : hint}
          </p>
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
        {/* The hint is read as the box takes the focus; that the wait is over, here, whether or not there is more to save. */}
        <p role="status" className="sr-only">
          {waited && !earlier ? "The earlier save has finished." : ""}
        </p>
        <Problem error={saving.error} />
      </div>
      {children}
      <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
        <Button type="button" variant="outline" className="max-sm:h-11" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" className="max-sm:h-11" disabled={!canSave} loading={onItsWay}>
          Save
        </Button>
      </div>
    </form>
  );
}

/** Why the brain refused, under what it refused. */
export function Problem({ error }: { error: Error | null }) {
  return error ? (
    <p role="alert" className="text-sm text-destructive">
      {sentence(error.message)}
    </p>
  ) : null;
}
