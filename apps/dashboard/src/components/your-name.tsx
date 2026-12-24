/** The dialog a person sets their own name in, opened from the account menu. */
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type RefObject, useId, useState } from "react";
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
import { ownNameProblem } from "@/lib/members";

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
  const [saving, setSaving] = useState(false);
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Held while the name is on its way.
        if (!saving) onOpenChange(o);
      }}
    >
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
            your email.
          </DialogDescription>
        </DialogHeader>
        <NameForm onSaving={setSaving} onClose={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

/** The form alone: mounted as the dialog opens, so it starts from the name as it is then. */
function NameForm({
  onSaving,
  onClose,
}: {
  onSaving: (saving: boolean) => void;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const me = useWhoami();
  const current = me.name ?? "";
  const [name, setName] = useState(current);
  const [problem, setProblem] = useState<string | null>(null);
  const id = useId();
  const save = useMutation({
    // Emptied, it goes back to the sign-in's.
    mutationFn: (next: string) => updateWhoami(next || null),
    onMutate: () => onSaving(true),
    onSettled: () => onSaving(false),
    onSuccess: (now) => {
      qc.setQueryData(["whoami"], now);
      // Every team's lists name them.
      void qc.invalidateQueries({ queryKey: ["members"] });
      void qc.invalidateQueries({ queryKey: ["people"] });
      toast.success(saidOf(now));
      onClose();
    },
    onError: (err: Error) => setProblem(sentence(err.message)),
  });

  const typed = name.trim();
  // Emptying it says something only of a name one chose.
  const canSave = typed !== current && (typed !== "" || me.nameChosen);
  return (
    <form
      noValidate
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (!canSave || save.isPending) return;
        const why = ownNameProblem(typed);
        setProblem(why);
        if (!why) save.mutate(typed);
      }}
    >
      <Field
        label="Name"
        htmlFor={id}
        hint={problem ? null : hintOf(me.name !== null, me.nameChosen)}
        error={problem}
      >
        <Input
          id={id}
          value={name}
          autoComplete="name"
          onChange={(e) => {
            setName(e.target.value);
            setProblem(null);
          }}
        />
      </Field>
      <DialogFooter>
        <Button type="button" variant="outline" disabled={save.isPending} onClick={onClose}>
          Cancel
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
