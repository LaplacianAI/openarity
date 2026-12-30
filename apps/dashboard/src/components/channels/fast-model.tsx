/**
 * The model that does the quick steps on people's computers, before the agent
 * is asked: which it is, and the box that changes it.
 */
import { useMutation, useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { toast } from "sonner";

import { listAgents, updateChannel } from "@/api";
import type { ListedChannel } from "@/api/types";
import { Field } from "@/components/registry-bits";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Mono } from "@/components/ui-bits";

type Props = {
  teamId: string;
  channel: ListedChannel;
  canWrite: boolean;
  onChanged: () => void;
};

export function FastModel({ teamId, channel, canWrite, onChanged }: Props) {
  const [open, setOpen] = useState(false);
  const has = channel.fast_model ?? null;
  return (
    <>
      {has ? <Mono className="break-all text-foreground">{has}</Mono> : "None"}
      <p className="mt-1 text-xs text-muted-foreground">
        {has
          ? "Does the quick steps on people's computers: open, press, type, scroll. Your agents do the rest."
          : "Your agents do every step on people's computers. A fast model does the quick ones sooner."}
      </p>
      {canWrite ? (
        <Button variant="outline" size="sm" className="mt-2 block" onClick={() => setOpen(true)}>
          {has ? "Change the fast model" : "Choose a fast model"}
        </Button>
      ) : null}
      {open ? (
        <ChooseFastModel
          teamId={teamId}
          channel={channel}
          onChanged={onChanged}
          onClose={() => setOpen(false)}
        />
      ) : null}
    </>
  );
}

function ChooseFastModel({
  teamId,
  channel,
  onChanged,
  onClose,
}: Omit<Props, "canWrite"> & { onClose: () => void }) {
  const has = channel.fast_model ?? null;
  const [name, setName] = useState(has ?? "");
  const listId = useId();
  const agents = useQuery({
    queryKey: ["agents", teamId, "names"],
    queryFn: () => listAgents(teamId),
  });
  // Suggested, not imposed: a name the gateway knows that no agent uses can be typed.
  const models = [
    ...new Set((agents.data?.items ?? []).map((a) => a.model?.name).filter(Boolean)),
  ] as string[];
  const save = useMutation({
    mutationFn: (next: string | null) => updateChannel(teamId, channel.id, { fast_model: next }),
    onSuccess: (c) => {
      toast.success(c.fast_model ? `${c.fast_model} does the quick steps` : "No fast model now");
      onChanged();
      onClose();
    },
  });
  const typed = name.trim();
  // The model is asked first, which takes a while. Until then nothing else is
  // saved, and the box stays: what came of it is told there.
  const saving = save.isPending;

  return (
    <Dialog open onOpenChange={(o) => (o || saving ? undefined : onClose())}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Fast model</DialogTitle>
          <DialogDescription>
            It hears what people say first, and does what is quick. It has no tools and no memory:
            what needs those goes to the agent.
          </DialogDescription>
        </DialogHeader>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (typed) save.mutate(typed);
          }}
          className="space-y-3"
        >
          <Field
            label="Model"
            htmlFor="fast-model"
            hint="As the model gateway names it. The models the team's agents use are suggested. Saving asks it one question first, so a wrong name is told here."
          >
            <Input
              id="fast-model"
              list={listId}
              value={name}
              maxLength={200}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => setName(e.target.value)}
            />
            <datalist id={listId}>
              {models.map((m) => (
                <option key={m} value={m} />
              ))}
            </datalist>
          </Field>
          {save.isError ? (
            <p role="alert" className="text-sm text-destructive">
              {save.error.message}
            </p>
          ) : null}
          <DialogFooter className="gap-2 sm:justify-between">
            {has ? (
              <Button
                type="button"
                variant="outline"
                className="text-destructive"
                loading={saving && save.variables === null}
                disabled={saving}
                onClick={() => save.mutate(null)}
              >
                Use none
              </Button>
            ) : (
              <span />
            )}
            <div className="flex gap-2">
              <Button type="button" variant="outline" disabled={saving} onClick={onClose}>
                Cancel
              </Button>
              <Button
                type="submit"
                disabled={saving || !typed || typed === has}
                loading={saving && save.variables !== null}
              >
                Save
              </Button>
            </div>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
