import { ChevronRight } from "lucide-react";
import { useId, useState } from "react";

import type { TeamSettings } from "@/api/types";
import { Field } from "@/components/registry-bits";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { SettingsDraft } from "@/lib/team-settings/draft";
import { cn } from "@/lib/utils";

/** What the header says without opening it: whether the brain wakes the machine, and whether it can. */
export function wakeSummary(draft: SettingsDraft, stored: TeamSettings): string {
  const url = draft.wakeURL.trim();
  if (url === "") return "Off";
  const was = stored.sandbox?.wake;
  const keyed = draft.wakeKey !== "" || (was?.key_set === true && was.url === url);
  return keyed ? "On · key set" : "On · needs a key";
}

/**
 * How the brain wakes a sandboxd machine its host paused for being idle. A
 * paused machine answers nothing and traffic to it does not wake it, so the
 * brain asks the host's own wake URL when a call gets no answer. Shut until
 * asked for: it is set once, and read only on a bad day. A wake already set
 * starts open, so a reader who cannot change it, and so cannot open it, sees it.
 */
export function WakeFields({
  stored,
  draft,
  set,
}: {
  stored: TeamSettings;
  draft: SettingsDraft;
  set: (patch: Partial<SettingsDraft>) => void;
}) {
  const [open, setOpen] = useState(draft.wakeURL !== "");
  const panel = useId();
  const was = stored.sandbox?.wake ?? null;
  const url = draft.wakeURL.trim();
  const keyKept = was?.key_set === true && was.url === url;

  return (
    <div className="space-y-3 border-t border-rule pt-4">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={panel}
        onClick={() => setOpen(!open)}
        className="-mx-1 flex w-[calc(100%+0.5rem)] items-center gap-1.5 rounded px-1 text-left hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
      >
        <ChevronRight
          aria-hidden
          className={cn(
            "size-4 shrink-0 text-muted-foreground transition-transform duration-(--dur-press) ease-(--ease-out) motion-reduce:transition-none",
            open && "rotate-90",
          )}
        />
        <span className="text-sm font-medium">Wake a paused machine</span>
        <span className="ml-auto text-xs text-muted-foreground">{wakeSummary(draft, stored)}</span>
      </button>
      {open ? (
        <div
          id={panel}
          className="space-y-4 pl-[1.375rem] transition-opacity duration-(--dur-press) ease-out starting:opacity-0 motion-reduce:transition-none"
        >
          <p className="text-xs text-muted-foreground">
            Some hosts pause an idle machine, and traffic to it does not wake it. With a wake URL,
            the brain wakes the machine itself when a call gets no answer, and the run tries again a
            minute later.
          </p>
          <Field
            label="Wake URL"
            htmlFor="settings-wake-url"
            hint="An https address. For Instabox, the machine's /wake URL: https://api.instabox.sh/v1/machines/<id>/wake."
          >
            <Input
              id="settings-wake-url"
              inputMode="url"
              spellCheck={false}
              autoComplete="off"
              value={draft.wakeURL}
              onChange={(e) => set({ wakeURL: e.target.value })}
            />
          </Field>
          <Field
            label="Wake key"
            htmlFor="settings-wake-key"
            hint={
              keyKept
                ? "A key is set. Leave this empty to keep it."
                : "Sent to the wake URL as a bearer token. For Instabox, an API key with the machines:write scope. Kept in the secret store and never shown again."
            }
          >
            <Input
              id="settings-wake-key"
              type="password"
              autoComplete="new-password"
              spellCheck={false}
              value={draft.wakeKey}
              onChange={(e) => set({ wakeKey: e.target.value })}
            />
          </Field>
          {url !== "" || draft.wakeKey !== "" ? (
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => set({ wakeURL: "", wakeKey: "" })}
            >
              Remove wake
            </Button>
          ) : null}
          {url === "" && was !== null ? (
            <p role="status" className="text-xs text-muted-foreground">
              Saving stops the brain waking this machine.
            </p>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
