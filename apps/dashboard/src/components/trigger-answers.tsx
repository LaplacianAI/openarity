import { Link } from "@tanstack/react-router";
import { ArrowRight } from "lucide-react";
import type { ReactNode } from "react";

import type { Schedule, Watcher } from "@/api/types";
import { KeyValue } from "@/components/facts";

/**
 * Where a schedule or watcher answers, with the way there, and the runs from
 * before it ran in its chat, while some are still in its own conversation.
 */
export function TriggerAnswers({
  item,
  inChat,
}: {
  item: Pick<Schedule | Watcher, "target" | "session_id" | "earlier_session_id">;
  /** Whether its runs are in a chat's conversation (useInChat). */
  inChat: boolean;
}) {
  const { target } = item;
  return (
    <>
      <KeyValue label="Answers">
        {target.kind === "own" ? "in its own conversation" : (target.label ?? target.kind)}
        {" · "}
        <Open sessionId={item.session_id}>
          {inChat ? "Open the chat" : "Open its conversation"}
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
