/** Renaming a channel: a button, and the dialog it opens. */
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { toast } from "sonner";

import { updateChannel } from "@/api";
import { pendingKey, peopleKey } from "@/api/channels";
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
import { channelNameRule } from "@/lib/channels";

/**
 * A new name for the channel, unique in the team. Its bots, chats, people and
 * hook URLs stay as they are, so it asks nothing first.
 */
export function RenameChannel({
  teamId,
  channel,
  onChanged,
}: {
  teamId: string;
  /** Only what the dialog reads: the channel to rename, and its name now. */
  channel: Pick<ListedChannel, "id" | "name">;
  onChanged: () => void;
}) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const [name, setName] = useState(channel.name);
  const nameId = useId();
  const save = useMutation({
    mutationFn: (next: string) => updateChannel(teamId, channel.id, { name: next }),
    onSuccess: (c) => {
      setOpen(false);
      toast.success(`Renamed to ${c.name}`);
      onChanged();
      // People's accounts and the waiting rows name their channel.
      void qc.invalidateQueries({ queryKey: peopleKey(teamId) });
      void qc.invalidateQueries({ queryKey: pendingKey(teamId) });
    },
  });
  const typed = name.trim();
  const problem = channelNameRule(name);
  const unchanged = typed === channel.name;
  const canSave = !problem && !unchanged;
  // Said once something is typed: an empty box on opening is not a mistake yet.
  const shown = unchanged ? null : problem;

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="mt-2 block"
        onClick={() => {
          setName(channel.name);
          save.reset();
          setOpen(true);
        }}
      >
        Rename
      </Button>
      <Dialog
        open={open}
        onOpenChange={(o) => {
          // Held while the rename is on its way.
          if (!save.isPending) setOpen(o);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Rename {channel.name}</DialogTitle>
            <DialogDescription>
              No other channel of the team may have the name. Its bots, chats, people and webhook
              addresses stay as they are.
            </DialogDescription>
          </DialogHeader>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (canSave && !save.isPending) save.mutate(typed);
            }}
            className="space-y-3"
          >
            <Field label="Name" htmlFor={nameId} error={shown}>
              <Input
                id={nameId}
                value={name}
                autoComplete="off"
                onChange={(e) => {
                  setName(e.target.value);
                  if (save.isError) save.reset();
                }}
              />
            </Field>
            {save.isError ? (
              <p role="alert" className="text-sm text-destructive">
                {save.error.message}
              </p>
            ) : null}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={save.isPending}
                onClick={() => setOpen(false)}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={!canSave} loading={save.isPending}>
                Rename
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}
