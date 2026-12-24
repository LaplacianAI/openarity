/** The dialog a person sets their own name in, opened from the account menu. */
import { useIsMutating, useMutation, useQueryClient } from "@tanstack/react-query";
import { type RefObject, useEffect, useId, useRef, useState } from "react";
import { toast } from "sonner";

import { updateWhoami } from "@/api";
import { useWhoami } from "@/api/session";
import type { Whoami } from "@/api/types";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NAME_MAX, ownNameProblem } from "@/lib/members";

export function YourName({
  open,
  onOpenChange,
  opener,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** What opened the menu this came from: focus goes back there. */
  opener: RefObject<HTMLElement | null>;
}) {
  const me = useWhoami();
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="sm:max-w-md"
        onCloseAutoFocus={(e) => {
          e.preventDefault();
          opener.current?.focus();
        }}
      >
        <DialogHeader>
          <DialogTitle>Your name</DialogTitle>
          <DialogDescription>
            What agents call you where a chat app does not give your name. Your teams see it beside
            your {me.email ? "email" : "sign-in id"}.
          </DialogDescription>
        </DialogHeader>
        <NameForm onClose={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

/** One name is set at a time, whichever dialog sent it: closed, its save goes on. */
const SETTING = ["whoami", "name"];

/** The form alone: mounted as the dialog opens, so it holds no edit from before. */
function NameForm({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const me = useWhoami();
  const current = me.name ?? "";
  // Only what was typed: until then the box follows the name, which a save from
  // before the dialog was opened again may still change.
  const [edited, setEdited] = useState<string | null>(null);
  const name = edited ?? current;
  const setting = useIsMutating({ mutationKey: SETTING }) > 0;
  const [problem, setProblem] = useState<string | null>(null);
  const id = useId();
  // Closed while the name is on its way, a refusal is said in a toast instead.
  const shown = useRef(false);
  useEffect(() => {
    shown.current = true;
    return () => {
      shown.current = false;
    };
  }, []);
  const save = useMutation({
    mutationKey: SETTING,
    // Emptied, it goes back to the sign-in's.
    mutationFn: (next: string) => updateWhoami(next || null),
    onSuccess: async (now) => {
      // One asked before the save and answered after it has the name before.
      await qc.cancelQueries({ queryKey: ["whoami"] });
      qc.setQueryData(["whoami"], now);
      // Every team's lists name them.
      void qc.invalidateQueries({ queryKey: ["members"] });
      void qc.invalidateQueries({ queryKey: ["people"] });
      void qc.invalidateQueries({ queryKey: ["approved"] });
      toast.success(saidOf(now));
      if (shown.current) onClose();
    },
    onError: (err: Error) => {
      const why = sentence(err.message);
      if (shown.current) setProblem(why);
      else toast.error(`Your name was not saved. ${why}`);
    },
  });

  const typed = name.trim();
  const long = [...typed].length;
  // Emptying it says something only of a name one chose.
  const canSave = !setting && typed !== current && (typed !== "" || me.nameChosen);
  return (
    <form
      noValidate
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (!canSave) return;
        const why = ownNameProblem(typed);
        setProblem(why);
        if (!why) save.mutate(typed);
      }}
    >
      <Field
        label="Name"
        htmlFor={id}
        hint={
          problem
            ? null
            : setting && !save.isPending
              ? "The name you set just now is still being saved."
              : hintOf(me.name !== null, me.nameChosen)
        }
        error={problem}
        limit={long > NAME_MAX - 14 ? `${long} of ${NAME_MAX}` : null}
      >
        <Input
          id={id}
          value={name}
          autoComplete="name"
          onChange={(e) => {
            // Put back as it was, it is no edit, and follows the name again.
            const v = e.target.value;
            setEdited(v === current ? null : v);
            setProblem(null);
          }}
        />
      </Field>
      {/* The box keeps focus as it is refused, so why is read out from here. */}
      <p role="status" className="sr-only">
        {problem}
      </p>
      <DialogFooter>
        {/* Once it is on its way there is nothing to cancel, only to leave. */}
        <Button type="button" variant="outline" onClick={onClose}>
          {save.isPending ? "Close" : "Cancel"}
        </Button>
        <Button type="submit" disabled={!canSave} loading={save.isPending}>
          Save
        </Button>
      </DialogFooter>
    </form>
  );
}

/** Where the name they have came from, and what changing it does. */
function hintOf(named: boolean, chosen: boolean): string {
  if (!named) return "Two or three words are enough.";
  return chosen
    ? "Leave it empty to go back to your sign-in's."
    : "From your sign-in. Change it, and yours is used instead.";
}

function saidOf(now: Whoami): string {
  if (!now.name) return "Your name is cleared, and your sign-in gives none";
  return now.name_chosen
    ? `You are ${now.name} now`
    : `You are ${now.name}, the name your sign-in gives`;
}

/** The brain's reason as a sentence: it writes them in lower case, with no stop. */
function sentence(s: string): string {
  const said = s.trim();
  return said.charAt(0).toUpperCase() + said.slice(1) + (/[.!?]$/.test(said) ? "" : ".");
}
