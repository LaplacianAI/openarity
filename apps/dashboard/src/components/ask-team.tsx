/**
 * Asking the team something: one of the four jobs the dashboard is for. The
 * question starts a conversation on the dashboard channel with the agent the
 * asker chose, which answers it or hands the work on, and the asker lands on
 * the conversation to watch it work and to reply.
 *
 * Offered on Home and in ⌘K, and only to someone who may start runs.
 */

import { useId, useState } from "react";

import { AnswererField, unchosen, useAnswerer } from "@/components/answerer";
import {
  AttachButton,
  AttachedList,
  dropTarget,
  RefusedFiles,
  useAttachments,
  useProgress,
} from "@/components/attachments";
import { useSay } from "@/components/composer";
import { Refusal } from "@/components/refusal";
import { isSend } from "@/components/send-key";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Textarea } from "@/components/ui/input";
import { askProblem, askRefusal } from "@/lib/ask";
import { cn } from "@/lib/utils";

/** The box on Home. */
export function AskTeam({ teamId }: { teamId: string }) {
  const [input, setInput] = useState("");
  const progress = useProgress();
  const answerer = useAnswerer(teamId);
  // A new conversation, started as the composer starts one.
  const ask = useSay(teamId, { kind: "start", answerer }, progress.report);
  const a = useAttachments({ busy: ask.isPending, changed: () => ask.isError && ask.reset() });
  const id = useId();

  const question = input.trim();
  const problem = askProblem(question);
  const sendable =
    (question !== "" || a.files.length > 0) &&
    problem === null &&
    a.refused.length === 0 &&
    answerer.agent !== null;
  const send = () => {
    if (!sendable || ask.isPending) return;
    progress.reset();
    // Opened on success, so the box is not cleared: it goes with the page.
    ask.mutate({ text: question, files: a.files });
  };

  return (
    <form
      aria-label="Ask the team"
      onSubmit={(e) => {
        e.preventDefault();
        send();
      }}
      {...a.dropProps}
      className={cn("space-y-3 bg-card p-4", dropTarget(a.dragging))}
    >
      <Field
        label="Ask the team"
        htmlFor={id}
        hint="The agent you choose answers, or hands the work to one that fits. You'll watch it work in the conversation, and can reply there. Ctrl+Enter or ⌘+Enter sends it."
        error={problem}
      >
        <Textarea
          id={id}
          value={input}
          rows={2}
          placeholder="What failed in last night's deploy, and who should look at it?"
          onChange={(e) => {
            setInput(e.target.value);
            if (ask.isError) ask.reset();
          }}
          onPaste={a.onPaste}
          onKeyDown={(e) => {
            if (isSend(e)) {
              e.preventDefault();
              send();
            }
          }}
          className="bg-background"
        />
      </Field>
      <AttachedList a={a} sending={ask.isPending} sent={progress.sent} />
      <div className="flex flex-col-reverse items-start gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="min-w-0 text-xs">
          {a.refused.length > 0 ? (
            <RefusedFiles a={a} />
          ) : ask.isError ? (
            <Refusal refusal={askRefusal(ask.error)} />
          ) : unchosen(answerer) ? (
            <p className="text-muted-foreground">Choose who answers it, then ask.</p>
          ) : null}
        </div>
        <div className="flex w-full flex-wrap items-center justify-end gap-2 sm:w-auto sm:flex-nowrap">
          <AnswererField teamId={teamId} answerer={answerer} className="w-full sm:w-auto" />
          <AttachButton onPick={a.add} disabled={ask.isPending} size="icon-sm" />
          <Button type="submit" size="sm" loading={ask.isPending} disabled={!sendable}>
            Ask
          </Button>
        </div>
      </div>
    </form>
  );
}
