import { useQueryClient } from "@tanstack/react-query";
import { type RefObject, useLayoutEffect, useRef, useState } from "react";

import { stopChain } from "@/api";
import { ApiError } from "@/api/client";
import type { ChainStopped, SessionChain } from "@/api/types";
import { AgentPath } from "@/components/handovers/agent-path";
import { Said } from "@/components/handovers/said";
import { type ChainsRead, chainsKey } from "@/components/handovers/use-session-chains";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { shortTokens } from "@/lib/budget";
import { focusFell, moveFocusTo } from "@/lib/focus";
import { plural } from "@/lib/format";
import { madeIn } from "@/lib/handovers";
import { cn } from "@/lib/utils";

const PART_WAY =
  "The chain is stopped, but one of its runs could not be asked to end. Stop again to ask it.";
const NOTHING_LEFT =
  "Nothing was left to stop: every run of the chain had ended or was already asked to stop.";
const UNTOLD = "The chain is stopped, but its chat could not be told.";

/** What a stop came to that the line does not show by itself; empty when it went as asked. */
function cameTo(s: ChainStopped): string {
  return s.untold && !s.part_way ? UNTOLD : "";
}

/**
 * Over a conversation, a line for each chain at work: who it went through,
 * how far it may go, what it has spent, and Stop for whoever may run things.
 * What a stop came to stays until a newer chain begins, as the line it was
 * pressed on goes with its chain; the question does too, and says so when its
 * chain ends under it.
 */
export function ChainLines({
  teamId,
  sessionId,
  read,
  canStop,
  home,
  className,
}: {
  teamId: string;
  sessionId: string;
  read: ChainsRead;
  canStop: boolean;
  /** What holds the conversation: focus goes there when the lines that held it go. */
  home: RefObject<HTMLElement | null>;
  className?: string;
}) {
  const { chains, error, retrying } = read;
  const newest = chains[0]?.id;
  const [came, setCame] = useState<{ newest: string | undefined; words: string } | null>(null);
  const [asked, setAsked] = useState<{ id: string; runId: string } | null>(null);
  const [stopping, setStopping] = useState<string | null>(null);
  const pressed = useRef<HTMLButtonElement | null>(null);
  const box = useRef<HTMLDivElement>(null);
  useKeptFocus(box, home);
  const atWork = chains.filter((c) => c.at_work);
  const note = came && came.newest === newest ? came.words : null;
  if (atWork.length === 0 && !note && !error && !asked) return null;
  return (
    <div
      ref={box}
      data-chain-lines
      className={cn("space-y-2 focus-visible:outline-2 focus-visible:outline-ring", className)}
    >
      {atWork.map((c) => (
        <ChainLine
          key={c.id}
          chain={c}
          canStop={canStop}
          stopping={stopping === c.id}
          onStop={(runId, button) => {
            pressed.current = button;
            setCame(null);
            setAsked({ id: c.id, runId });
          }}
        />
      ))}
      {note ? (
        <div role="status">
          <Said>{note}</Said>
        </div>
      ) : null}
      {error ? (
        <div role="alert" className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <Said>This conversation's hand-overs could not be read: {error.message}</Said>
          <Button
            variant="outline"
            size="sm"
            // Not disabled: that would drop the keyboard to the page.
            aria-disabled={retrying || undefined}
            onClick={() => {
              if (!retrying) read.retry();
            }}
            className="aria-disabled:cursor-default aria-disabled:opacity-60 max-md:h-11"
          >
            {retrying ? "Trying again…" : "Try again"}
          </Button>
        </div>
      ) : null}
      {asked ? (
        <AskToStop
          key={asked.id}
          teamId={teamId}
          sessionId={sessionId}
          runId={asked.runId}
          ended={!atWork.some((c) => c.id === asked.id)}
          onPending={(on) => setStopping(on ? asked.id : null)}
          onCame={(words) => setCame(words ? { newest, words } : null)}
          onClose={() => setAsked(null)}
          back={() => (pressed.current?.isConnected ? pressed.current : box.current)}
        />
      ) : null}
    </div>
  );
}

/**
 * Keeps the keyboard in the conversation as the lines go: focus that was in
 * them, or on them, moves to `home` rather than to the top of the page.
 */
function useKeptFocus(box: RefObject<HTMLDivElement | null>, home: RefObject<HTMLElement | null>) {
  // Read before this render's changes reach the page.
  const inside = box.current?.contains(document.activeElement) ?? false;
  useLayoutEffect(() => {
    if (inside && focusFell() && home.current) moveFocusTo(home.current);
  });
}

function ChainLine({
  chain: c,
  canStop,
  stopping,
  onStop,
}: {
  chain: SessionChain;
  canStop: boolean;
  /** This reader's stop is on its way. */
  stopping: boolean;
  onStop: (runId: string, button: HTMLButtonElement) => void;
}) {
  const made = madeIn(c);
  const winding = c.stopped_at !== null && !c.stoppable;
  const busy = winding || stopping;
  const { run_id: runId } = c;
  return (
    <section
      aria-label="The chain at work"
      data-chain={winding ? "stopping" : "at-work"}
      className="space-y-1.5 rounded-lg bg-card px-3 py-2"
    >
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted-foreground">
        <span className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1">
          <span className="font-medium text-foreground">Chain</span>
          <AgentPath path={c.path} short />
        </span>
        <span className="flex items-center gap-2">
          <span aria-hidden className="flex flex-wrap gap-1">
            {Array.from({ length: c.max_handovers }, (_, i) => (
              <span
                // biome-ignore lint/suspicious/noArrayIndexKey: the dots are places in a row and nothing else
                key={i}
                className={cn(
                  "size-1.5 rounded-full",
                  i < made ? "bg-running" : "bg-border-strong",
                )}
              />
            ))}
          </span>
          <span className="tabular-nums">
            {made} of {plural(c.max_handovers, "hand-over")}
          </span>
        </span>
        <span className="flex items-center gap-2">
          <span aria-hidden className="h-1.5 w-16 overflow-hidden rounded-full bg-border-strong">
            <span
              className="block h-full rounded-full bg-foreground/45"
              style={{ width: `${Math.min(100, Math.round((c.spent / c.budget) * 100))}%` }}
            />
          </span>
          <span className="tabular-nums">
            {shortTokens(c.spent)} of {shortTokens(c.budget)} tokens
          </span>
        </span>
        {canStop && runId ? (
          <Button
            variant="outline"
            size="sm"
            aria-disabled={busy || undefined}
            onClick={(e) => {
              if (!busy) onStop(runId, e.currentTarget);
            }}
            className="w-full aria-disabled:cursor-default aria-disabled:opacity-60 max-md:h-11 md:ml-auto md:w-auto"
          >
            {busy ? "Stopping…" : "Stop chain"}
          </Button>
        ) : null}
      </div>
      {c.stopped_at !== null && c.stoppable && !stopping ? (
        <p role="alert" className="text-xs text-destructive">
          {canStop ? PART_WAY : "The chain is stopped, but one of its runs is still going."}
        </p>
      ) : null}
    </section>
  );
}

/** Asked once before a stop: it ends runs other people may be watching. */
function AskToStop({
  teamId,
  sessionId,
  runId,
  ended,
  onPending,
  onCame,
  onClose,
  back,
}: {
  teamId: string;
  sessionId: string;
  runId: string;
  /** The chain ended while this was open, by itself or by someone else's stop. */
  ended: boolean;
  onPending: (on: boolean) => void;
  onCame: (words: string) => void;
  onClose: () => void;
  /** Where focus goes as this closes: the button pressed, or the lines once it is gone. */
  back: () => HTMLElement | null;
}) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(true);
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);

  const stop = async () => {
    setPending(true);
    onPending(true);
    setProblem(null);
    try {
      onCame(cameTo(await stopChain(teamId, runId)));
      setOpen(false);
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        onCame(NOTHING_LEFT);
        setOpen(false);
      } else {
        setProblem(err instanceof Error ? err.message : String(err));
      }
    }
    setPending(false);
    // Read before the button is let go, so it never offers a stop just made.
    await qc.invalidateQueries({ queryKey: chainsKey(teamId, sessionId) });
    onPending(false);
  };

  const over = ended && !pending;
  return (
    <Dialog open={open} onOpenChange={(o) => !pending && setOpen(o)}>
      <DialogContent
        className="sm:max-w-md"
        onCloseAutoFocus={(e) => {
          e.preventDefault();
          const to = back();
          if (to) moveFocusTo(to);
          onClose();
        }}
      >
        <DialogHeader>
          <DialogTitle>{over ? "The chain has ended" : "Stop this chain?"}</DialogTitle>
          <DialogDescription>
            {over
              ? "Nothing of it is at work any more, so there is nothing to stop."
              : "Every run at work in it ends within 15 seconds, and nothing more is handed over. What was already sent stays sent."}
          </DialogDescription>
        </DialogHeader>
        {problem && !over ? (
          <p role="alert" className="text-xs text-destructive">
            {problem}
          </p>
        ) : null}
        <DialogFooter>
          {over ? (
            <Button variant="outline" onClick={() => setOpen(false)}>
              Close
            </Button>
          ) : (
            <>
              <Button variant="ghost" disabled={pending} onClick={() => setOpen(false)}>
                Keep going
              </Button>
              <Button variant="destructive" loading={pending} onClick={() => void stop()}>
                Stop chain
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
