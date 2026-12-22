import { Link } from "@tanstack/react-router";
import { ArrowRight } from "lucide-react";
import type { ReactNode } from "react";

import type { Schedule, Watcher } from "@/api/types";
import { KeyValue } from "@/components/facts";
import { answersInChat } from "@/lib/schedules";

/**
 * Where a schedule or watcher answers, with the way there, and the runs from
 * before it ran in its chat, while some are still in its own conversation.
 */
export function TriggerAnswers({ item }: { item: Schedule | Watcher }) {
  const { target } = item;
  return (
    <>
      <KeyValue label="Answers">
        {target.kind === "own" ? "in its own conversation" : (target.label ?? target.kind)}
        {" · "}
        <Open sessionId={item.session_id}>
          {answersInChat(target) ? "Open the chat" : "Open its conversation"}
        </Open>
      </KeyValue>
      {item.earlier_session_id ? (
        <KeyValue label="Earlier runs">
          Some are still in its own conversation{" · "}
          <Open sessionId={item.earlier_session_id}>Open them</Open>
        </KeyValue>
      ) : null}
    </>
  );
}

function Open({ sessionId, children }: { sessionId: string; children: ReactNode }) {
  return (
    <Link
      to="/ui/sessions/$sessionId"
      params={{ sessionId }}
      className="inline-flex items-center gap-1 text-primary underline-offset-4 hover:underline"
    >
      {children}
      <ArrowRight aria-hidden className="size-3" />
    </Link>
  );
}
