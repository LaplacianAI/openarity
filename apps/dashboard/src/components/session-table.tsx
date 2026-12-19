/**
 * Conversations as a table: each one's name and kind, its channel, who it is
 * with, the last thing said, its latest run and when it was last active.
 * Each row opens the conversation.
 */
import { Link, useNavigate } from "@tanstack/react-router";

import type { ListedSession } from "@/api/types";
import { Time } from "@/components/facts";
import { StatusPill } from "@/components/status";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { sessionName } from "@/lib/sessions";

/** The columns after a conversation's name, in the order they are shown. */
export const SESSION_COLUMNS = ["channel", "with", "last", "run", "active"] as const;
export type SessionColumn = (typeof SESSION_COLUMNS)[number];

export function SessionTable({
  sessions,
  label = "Sessions in this team",
  columns = SESSION_COLUMNS,
}: {
  sessions: ListedSession[];
  label?: string;
  /** The columns shown beside each name: a page that is one channel's leaves out the channel. */
  columns?: readonly SessionColumn[];
}) {
  const navigate = useNavigate();
  const has = (c: SessionColumn) => columns.includes(c);
  return (
    <Table stack="md" aria-label={label}>
      <TableHeader>
        <tr>
          <TableHead>Session</TableHead>
          {has("channel") ? <TableHead>Channel</TableHead> : null}
          {has("with") ? <TableHead>With</TableHead> : null}
          {has("last") ? <TableHead>Last message</TableHead> : null}
          {has("run") ? <TableHead>Latest run</TableHead> : null}
          {has("active") ? <TableHead>Last active</TableHead> : null}
        </tr>
      </TableHeader>
      <TableBody>
        {sessions.map((s) => (
          <TableRow
            key={s.id}
            onOpen={() =>
              void navigate({ to: "/ui/sessions/$sessionId", params: { sessionId: s.id } })
            }
          >
            {/* The name and the last message share the width the others leave,
                three parts to two, each cut to a line: a long first question
                must not push the row past the frame. */}
            <TableCell className="sm:w-3/5 sm:max-w-0 stacked:w-auto stacked:max-w-none">
              <span className="flex min-w-0 items-baseline gap-2">
                <Link
                  to="/ui/sessions/$sessionId"
                  params={{ sessionId: s.id }}
                  tabIndex={-1}
                  title={sessionName(s)}
                  className="truncate font-medium hover:underline"
                >
                  {sessionName(s)}
                </Link>
                <span className="shrink-0 text-xs text-muted-foreground">{s.kind}</span>
              </span>
            </TableCell>
            {/* Bounded on the span: a cell's own max-width is not honoured in an
                auto-layout table. */}
            {has("channel") ? (
              <TableCell label="Channel" className="text-muted-foreground">
                <span className="block max-w-[16ch] truncate stacked:max-w-none">
                  {s.channel_name ?? "None"}
                </span>
              </TableCell>
            ) : null}
            {has("with") ? (
              <TableCell label="With">
                <span className="block max-w-[16ch] truncate stacked:max-w-none">
                  {s.participant ?? "—"}
                </span>
              </TableCell>
            ) : null}
            {has("last") ? (
              <TableCell
                label="Last message"
                className="text-muted-foreground sm:w-2/5 sm:max-w-0 stacked:w-auto stacked:max-w-none"
              >
                {/* A stranger's words: text, cut to a line. */}
                <span className="block min-w-0 truncate">
                  {s.last_message ?? "Nothing said yet"}
                </span>
              </TableCell>
            ) : null}
            {has("run") ? (
              <TableCell label="Latest run" className="whitespace-nowrap">
                {s.latest_run_status ? (
                  <StatusPill status={s.latest_run_status} />
                ) : (
                  <span className="text-xs text-muted-foreground">No run</span>
                )}
              </TableCell>
            ) : null}
            {has("active") ? (
              <TableCell label="Last active" className="whitespace-nowrap text-muted-foreground">
                <Time iso={s.last_message_at} />
              </TableCell>
            ) : null}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
