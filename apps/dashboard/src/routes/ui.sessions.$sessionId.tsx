import {
  type InfiniteData,
  type UseInfiniteQueryResult,
  useInfiniteQuery,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { createFileRoute, Link, Navigate } from "@tanstack/react-router";
import { ArrowDown, ChevronRight, Loader2, Paperclip } from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";

import {
  downloadAttachment,
  getRun,
  listAttachments,
  listMembers,
  listSessionRuns,
  sendSessionMessage,
} from "@/api";
import { useTeamChannels } from "@/api/channels";
import { nextCursorOf } from "@/api/client";
import { type LinkedTeam, useLinkedTeam } from "@/api/linked-team";
import { RUN_WRITE, TEAM_SETTINGS, usePermissions } from "@/api/permissions";
import { useAuthConfig, useMe } from "@/api/session";
import { sessionMeta } from "@/api/session-meta";
import type { Attachment, Page, Run, Session } from "@/api/types";
import { useChoose } from "@/components/choose";
import { Composer } from "@/components/composer";
import { ConversationView, type Surfaces } from "@/components/conversation-view";
import { Time } from "@/components/facts";
import { saveDownload } from "@/components/file-chip";
import { ChainLines } from "@/components/handovers/chain-lines";
import { useSessionChains } from "@/components/handovers/use-session-chains";
import { isLive, RunDetail } from "@/components/run-detail";
import { RunFeedbackControls, useCanGiveFeedback } from "@/components/run-feedback";
import { RunSwitcher } from "@/components/run-switcher";
import { useSessionStream } from "@/components/session-stream";
import { ErrorState } from "@/components/states";
import { StatusPill } from "@/components/status";
import { TriggerStrip } from "@/components/trigger-strip";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { EmptyState } from "@/components/ui-bits";
import { placeOf } from "@/lib/channels";
import { awaitsReply } from "@/lib/conversation";
import { useFollowEnd } from "@/lib/follow-end";
import { fileSize } from "@/lib/format";
import { useFoundApp } from "@/lib/found";
import { useMediaQuery } from "@/lib/media";
import { memberAccount, memberAuthor } from "@/lib/members";
import { atRest, type Conversation as Folded, handoverSignal } from "@/lib/session-stream";
import { sessionName } from "@/lib/sessions";
import {
  appReaderText,
  elsewhereText,
  type OpenField,
  openField,
  type Reader,
} from "@/lib/surface";
import type { AppAccess } from "@/lib/use-app-bridge";
import { cn } from "@/lib/utils";

type Tab = "messages" | "runs";

/**
 * Which tab is open and which run is shown live in the URL, so a run's trace
 * can be linked to. Both keys are always returned: the router lays what this
 * returns over the query string as it was parsed, so a key left out would let
 * a bad value through untouched. A run id that parsed as a number is still an
 * id.
 */
type SessionSearch = {
  tab?: Tab | undefined;
  run?: string | undefined;
  /** A call in the run to open and scroll to: a request links to the call it asked about. */
  call?: string | undefined;
  /**
   * The team the conversation is in, as a link from a chat names it: the
   * dashboard's own addresses carry no team, so it is chosen from this.
   */
  team?: string | undefined;
  /** A tool's own screen in the conversation to scroll to, by its ref: a chat's link names it. */
  app?: string | undefined;
};

/** A non-empty string from the query string, or nothing. */
function nonEmpty(v: unknown): string | undefined {
  return typeof v === "string" && v !== "" ? v : undefined;
}

function sessionSearch(search: Record<string, unknown>): SessionSearch {
  const { tab, run, call, team, app } = search;
  return {
    tab: tab === "messages" || tab === "runs" ? tab : undefined,
    run:
      (typeof run === "string" && run !== "") || typeof run === "number" ? String(run) : undefined,
    call: nonEmpty(call),
    // A team's id is a UUID, written lower case by the brain: a link in capitals is the same team.
    team: nonEmpty(team)?.toLowerCase(),
    app: nonEmpty(app),
  };
}

export const Route = createFileRoute("/ui/sessions/$sessionId")({
  validateSearch: sessionSearch,
  component: SessionPage,
});

/**
 * The session's own details. A 404 is not an error to show: the page still
 * has its messages and runs to answer for themselves, and titles with the id.
 */
function useSession(teamId: string | null, sessionId: string) {
  const qc = useQueryClient();
  return useQuery({
    ...sessionMeta(teamId, sessionId),
    // Whichever filtered list the reader came from already holds the row.
    placeholderData: () =>
      qc
        .getQueriesData<{ pages: Page<Session>[] }>({ queryKey: ["sessions", teamId, "paged"] })
        .flatMap(([, data]) => data?.pages.flatMap((p) => p.items) ?? [])
        .find((s) => s.id === sessionId),
    enabled: Boolean(teamId),
  });
}

function SessionPage() {
  const { sessionId } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const linked = useLinkedTeam(search.team, () =>
    // Chosen: the address lets go of it, so choosing another team later is not undone.
    navigate({ search: (prev) => ({ ...prev, team: undefined }), replace: true }),
  );
  // Until the team a link names is the one open, nothing is read for another.
  const teamId = linked.status === "open" ? linked.teamId : null;
  const session = useSession(teamId, sessionId);
  // Kept by the page, not the conversation, which is drawn again when the
  // layout or the tab changes: a field takes focus once, however often.
  const fieldsSeen = useRef(new Set<string>());
  // The screen a link named, once found: kept here, as the conversation is
  // drawn again when the tab or the layout changes. Another conversation
  // finds its own.
  const appFound = useRef<{ session: string; ref: string | null }>({
    session: sessionId,
    ref: null,
  });
  if (appFound.current.session !== sessionId) appFound.current = { session: sessionId, ref: null };

  const runs = useInfiniteQuery({
    queryKey: ["sessions", teamId, sessionId, "runs"],
    queryFn: ({ pageParam }) => listSessionRuns(teamId as string, sessionId, pageParam),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
    enabled: Boolean(teamId),
    // While the newest run works, its answer is read again until it lands:
    // the conversation shows it whether or not its trace is open. A reply
    // still on its way to the channel is read again too, more slowly: its
    // next try can be an hour off.
    refetchInterval: (q) => {
      const newest = q.state.data?.pages[0]?.items[0];
      if (newest && isLive(newest.status)) return LIVE_EVERY_MS;
      return awaitsReply(q.state.data?.pages.flatMap((p) => p.items) ?? [])
        ? REPLY_EVERY_MS
        : false;
    },
  });

  // A failed or running latest run is what the reader came for, so a phone
  // opens on it; a tab the reader chose always wins.
  const latest = runs.data?.pages[0]?.items[0];
  const needsLook = latest?.status === "failed" || latest?.status === "running";
  const tab: Tab = search.tab ?? defaultTab({ run: search.run, app: search.app, needsLook });
  const s = session.data ?? null;
  const title = s ? sessionName(s) : sessionId;
  const loadedRuns = runs.data?.pages.reduce((n, p) => n + p.items.length, 0) ?? 0;
  // Wide enough for both: the conversation beside the run it started.
  const sideBySide = useMediaQuery("(min-width: 80rem)");
  const runsPanel = teamId ? (
    <Runs
      teamId={teamId}
      sessionId={sessionId}
      runs={runs}
      selected={search.run ?? null}
      focusCall={search.run ? search.call : undefined}
      onChanged={() => runs.refetch()}
      pane={sideBySide}
    />
  ) : null;

  return (
    // Side by side, the page fills the sheet and each half scrolls on its
    // own: what arrives in the conversation never moves the run beside it.
    <div
      data-fills-sheet={sideBySide && teamId ? "" : undefined}
      className={cn(
        "space-y-6",
        sideBySide && teamId && "flex h-full min-h-0 flex-col space-y-0 gap-6",
      )}
    >
      <header className="space-y-2">
        <nav aria-label="Breadcrumb">
          <ol className="flex min-w-0 items-center gap-1 text-xs text-muted-foreground">
            <li>
              <Link
                to="/ui/sessions"
                className="rounded underline-offset-4 hover:text-foreground hover:underline focus-visible:outline-2 focus-visible:outline-ring"
              >
                Sessions
              </Link>
            </li>
            <li aria-hidden>
              <ChevronRight className="size-3" />
            </li>
            <li aria-current="page" className="min-w-0 truncate text-foreground">
              {title}
            </li>
          </ol>
        </nav>
        <h1 className="truncate text-xl font-semibold tracking-tight">{title}</h1>
        {s ? (
          <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-muted-foreground">
            <StatusPill status={s.status} className="text-sm text-foreground" />
            <span aria-hidden>·</span>
            <span>{s.kind}</span>
            <span aria-hidden>·</span>
            <span>
              started <Time iso={s.started_at} />
            </span>
            <span aria-hidden>·</span>
            <span>
              last message <Time iso={s.last_message_at} />
            </span>
          </p>
        ) : session.isError ? (
          <ErrorState
            what="this session's details"
            error={session.error}
            onRetry={() => session.refetch()}
            retrying={session.isRefetching}
          />
        ) : session.isPending && teamId ? (
          <Skeleton className="h-4 w-64" />
        ) : null}
        {/* Itself nothing on a conversation no schedule or watcher owns. */}
        {s && teamId ? <TriggerStrip teamId={teamId} session={s} /> : null}
      </header>

      {teamGate(linked) ??
        (!teamId ? (
          <EmptyState title="No team" body="Join or create a team to see its sessions." />
        ) : sideBySide ? (
          <div className="grid min-h-0 flex-1 grid-cols-[minmax(0,2fr)_minmax(0,3fr)] gap-8">
            <section aria-labelledby="conversation" className="flex min-h-0 flex-col gap-3">
              <h2 id="conversation" className="text-base font-medium">
                Conversation
              </h2>
              <Conversation
                teamId={teamId}
                sessionId={sessionId}
                session={s}
                runs={runs}
                fieldsSeen={fieldsSeen.current}
                focusApp={search.app}
                appFound={appFound.current}
                pane
              />
            </section>
            <section aria-labelledby="runs" className="flex min-h-0 flex-col gap-3">
              <h2 id="runs" className="flex items-center gap-2 text-base font-medium">
                Runs
                {runs.isSuccess ? (
                  <span className="text-sm font-normal text-muted-foreground tabular-nums">
                    {loadedRuns}
                  </span>
                ) : null}
              </h2>
              {runsPanel}
            </section>
          </div>
        ) : (
          <Tabs
            value={tab}
            onValueChange={(v) =>
              navigate({ search: (prev) => ({ ...prev, tab: v as Tab }), replace: true })
            }
            className="gap-4"
          >
            <TabsList>
              <TabsTrigger value="messages">Conversation</TabsTrigger>
              <TabsTrigger value="runs">
                Runs
                {runs.isSuccess ? (
                  <span className="rounded-full bg-card px-1.5 text-xs font-medium tabular-nums text-muted-foreground">
                    {loadedRuns}
                  </span>
                ) : null}
              </TabsTrigger>
            </TabsList>
            <TabsContent value="messages">
              <Conversation
                teamId={teamId}
                sessionId={sessionId}
                session={s}
                runs={runs}
                fieldsSeen={fieldsSeen.current}
                focusApp={search.app}
                appFound={appFound.current}
              />
            </TabsContent>
            <TabsContent value="runs">{runsPanel}</TabsContent>
          </Tabs>
        ))}
    </div>
  );
}

/** Which tab a page opens on when the address names none. */
function defaultTab({
  run,
  app,
  needsLook,
}: {
  run: string | undefined;
  app: string | undefined;
  needsLook: boolean;
}): Tab {
  // A link to a screen opens where the screen is drawn; a run, or one that
  // failed or works now, on the runs.
  if (app) return "messages";
  return run || needsLook ? "runs" : "messages";
}

/** What stands in for the conversation while a link's team is opened, or when it cannot be. */
function teamGate(linked: LinkedTeam): ReactNode | null {
  switch (linked.status) {
    case "open":
      return null;
    case "opening":
      return (
        <div className="space-y-3" role="status" aria-label="Opening its team">
          <Skeleton className="h-14 w-full" />
        </div>
      );
    case "elsewhere":
      return (
        <EmptyState
          title="Not in your teams"
          body="This conversation is in a team you are not in, or one that no longer exists. If it is a team you should be in, someone in it can add you."
          action={
            <Button asChild variant="outline">
              <Link to="/ui/sessions">Your sessions</Link>
            </Button>
          }
        />
      );
    case "failed":
      return <ErrorState what={linked.what} error={linked.error} onRetry={linked.retry} />;
  }
}

/* --------------------------------------------------------------- messages */

/** How often a working run is read again for its answer. */
const LIVE_EVERY_MS = 3000;
const REPLY_EVERY_MS = 15_000;

/**
 * The conversation: what people said, and each run with what it was asked
 * and what it answered, oldest first like a chat. Both are paged newest
 * first, so "Load more" sits above and brings back what was earlier.
 */
function Conversation({
  teamId,
  sessionId,
  session,
  runs,
  fieldsSeen,
  focusApp,
  appFound,
  pane = false,
}: {
  teamId: string;
  sessionId: string;
  session: Session | null;
  runs: RunsQuery;
  /** The fields this page has seen open, by id: each moves focus once at most. */
  fieldsSeen: Set<string>;
  /** A tool's screen to scroll to once it is drawn, by its ref. */
  focusApp?: string | undefined;
  /** Which screen this page has found already, kept by the page. */
  appFound?: { ref: string | null };
  /** A pane of its own, which scrolls by itself with the composer under it. */
  pane?: boolean;
}) {
  const stream = useSessionStream(teamId, sessionId);
  const c = stream.conversation;
  const handedOver = useSessionChains(teamId, sessionId, handoverSignal(c));
  const field = openField(c);
  const attachments = useInfiniteQuery({
    queryKey: ["sessions", teamId, sessionId, "attachments"],
    queryFn: ({ pageParam }) => listAttachments(teamId, sessionId, pageParam),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursorOf,
  });

  // Who a message's sender was bound to, by the team's members.
  const members = useQuery({
    queryKey: ["members", teamId],
    queryFn: () => listMembers(teamId),
    retry: false,
  });
  const memberOf = (userId: string) => members.data?.items.find((x) => x.user_id === userId);
  const nameOf = (userId: string) => {
    const m = memberOf(userId);
    return m ? memberAuthor(m) : null;
  };
  // Who approved a tool or stopped a chain: by their account, as a name is
  // anyone's to choose.
  const accountOf = (userId: string) => {
    const m = memberOf(userId);
    return m ? memberAccount(m) : null;
  };
  const me = useMe();
  // A field that opens asks for the next message: the composer takes focus,
  // unless the reader is already somewhere else on the page. Only a field
  // that opens while its run is at work, which is one that opened just now:
  // one already open when the page was opened was shown by a run that has
  // since ended its turn, and on a phone focus would raise the keyboard over
  // a conversation being read. No clock decides it: the brain's and the
  // browser's differ.
  const fieldId = field?.id ?? null;
  const fieldLive = field !== null && isAtWork(c.runs[field.runId]?.status);
  // Seen once the reader may reply, so a field that arrives before their
  // access has loaded is still focused when the composer comes.
  const access = useAccess(teamId, session, me);
  const replying = access.known && access.mine && access.canWrite;
  const canRun = access.canWrite;
  useEffect(() => {
    if (fieldId === null || fieldsSeen.has(fieldId)) return;
    if (fieldLive && !replying) return;
    fieldsSeen.add(fieldId);
    if (!fieldLive) return;
    const at = document.activeElement;
    if (at === null || at === document.body) document.getElementById(COMPOSER)?.focus();
  }, [fieldId, fieldLive, replying, fieldsSeen]);
  const surfaces = useSurfaces({ teamId, sessionId, session, me, nameOf, conversation: c });
  const apps = useApps({ teamId, sessionId, session, me, nameOf });

  const [failed, setFailed] = useState<string | null>(null);
  const download = async (f: Pick<Attachment, "id" | "filename">) => {
    setFailed(null);
    try {
      saveDownload(await downloadAttachment(teamId, sessionId, f.id), f.filename);
    } catch (err) {
      setFailed(`${f.filename}: ${err instanceof Error ? err.message : String(err)}`);
    }
  };
  const files = attachments.data?.pages.flatMap((p) => p.items) ?? [];
  const body = useRef<HTMLDivElement>(null);
  // Takes the focus the chain's line held when that goes: the pane's scroller,
  // so the arrows go on scrolling, or the whole where the page scrolls.
  const home = useRef<HTMLDivElement>(null);
  // The scroller changes with the layout: this pane, the sheet from a tablet
  // up, or the window on a phone.
  const tablet = useMediaQuery("(min-width: 48rem)");
  const follow = useFollowEnd(body, c, pane ? "pane" : tablet ? "sheet" : "window");
  const found = useFoundApp(focusApp, appFound, follow.leave);
  const feedbackOn = useCanGiveFeedback(teamId);
  const writing = (
    <Writing
      teamId={teamId}
      sessionId={sessionId}
      session={session}
      me={me}
      behind={follow.behind}
      onJump={follow.jump}
      pane={pane}
      field={field}
    />
  );

  return (
    <section
      ref={pane ? undefined : home}
      aria-label="Messages"
      className={cn(
        "focus-visible:outline-2 focus-visible:outline-ring",
        pane ? "flex min-h-0 flex-1 flex-col" : "space-y-4",
      )}
    >
      <ChainLines
        teamId={teamId}
        sessionId={sessionId}
        read={handedOver}
        canStop={canRun}
        home={home}
        className={
          pane
            ? "shrink-0 pb-3"
            : "sticky top-12 z-10 -mx-4 bg-sheet px-4 py-2 md:top-0 md:mx-0 md:px-0"
        }
      />
      <div
        ref={pane ? home : undefined}
        data-scroller={pane ? "" : undefined}
        // Named, as focus may land here.
        {...(pane ? { role: "group", "aria-label": "Conversation" } : {})}
        // The room round the turns is for their focus rings, which this would clip.
        className={
          pane
            ? "relative -mt-2 -ml-2 min-h-0 flex-1 overflow-y-auto pt-2 pr-3 pb-2 pl-2 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
            : undefined
        }
      >
        <div ref={body} className="space-y-4">
          {stream.failed !== null ? (
            <ErrorState
              what="the conversation"
              error={stream.failed}
              onRetry={stream.retry}
              retrying={false}
            />
          ) : stream.loading ? (
            <div className="space-y-3" role="status" aria-label="Loading messages">
              <Skeleton className="h-14 w-full" />
              <Skeleton className="h-14 w-4/5" />
            </div>
          ) : c.order.length === 0 ? (
            <p className="text-sm text-muted-foreground">Nothing has been said here.</p>
          ) : (
            <ConversationView
              teamId={teamId}
              conversation={c}
              sessionId={sessionId}
              rows={runs.data?.pages.flatMap((p) => p.items)}
              people={{ nameOf, accountOf, me }}
              surfaces={surfaces}
              apps={apps}
              found={found}
              chains={handedOver.chains}
              afterRun={(id) =>
                // A delegate's run is not the answer; only the run a person's message got is rated.
                feedbackOn && c.runs[id]?.parent === null && c.runs[id]?.status === "succeeded" ? (
                  <RunFeedbackControls teamId={teamId} sessionId={sessionId} runId={id} />
                ) : null
              }
              files={{
                open: (f) => void download(f),
                load: (f, signal) => downloadAttachment(teamId, sessionId, f.id, signal),
              }}
            />
          )}
          {stream.reconnecting ? (
            <p role="status" className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <Loader2 aria-hidden className="size-3 animate-spin" />
              The connection dropped. Following the conversation again…
            </p>
          ) : null}

          {attachments.isError ? (
            <ErrorState
              what="the attachments"
              error={attachments.error}
              onRetry={() => attachments.refetch()}
              retrying={attachments.isRefetching}
            />
          ) : files.length > 0 ? (
            <section aria-label="Attachments" className="space-y-2 pt-2">
              <h3 className="text-sm font-medium">Attachments</h3>
              <ul className="divide-y divide-rule rounded-lg bg-card text-sm">
                {files.map((f) => (
                  <li key={f.id} className="flex items-center justify-between gap-3 px-3 py-2">
                    <button
                      type="button"
                      className="inline-flex min-w-0 items-center gap-2 truncate rounded text-left underline-offset-2 hover:underline focus-visible:outline-2 focus-visible:outline-ring"
                      aria-label={`Download ${f.filename}`}
                      onClick={() => void download(f)}
                    >
                      <Paperclip aria-hidden className="size-3.5 shrink-0 text-muted-foreground" />
                      <span className="truncate">{f.filename}</span>
                    </button>
                    <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
                      {f.media_type} · {fileSize(f.size_bytes)}
                    </span>
                  </li>
                ))}
              </ul>
              {failed ? (
                <p role="alert" className="text-xs text-destructive">
                  {failed}
                </p>
              ) : null}
              {attachments.hasNextPage ? (
                <Button
                  variant="outline"
                  size="sm"
                  loading={attachments.isFetchingNextPage}
                  onClick={() => attachments.fetchNextPage()}
                >
                  More attachments
                </Button>
              ) : null}
            </section>
          ) : null}
        </div>
      </div>

      {writing}
    </section>
  );
}

/**
 * Where the reader writes: a reply in their own conversation on the
 * dashboard, or, anywhere else, why not and a way to start one of their own.
 * Pinned to the bottom of the view, above the phone's bar.
 */
function Writing({
  teamId,
  sessionId,
  session,
  me,
  behind,
  onJump,
  pane = false,
  field = null,
}: {
  teamId: string;
  sessionId: string;
  session: Session | null;
  me: string | null;
  behind: boolean;
  onJump: () => void;
  /** Under its own pane, outside what scrolls, so it need not stick. */
  pane?: boolean;
  /** The field shown last, which the next reply answers. */
  field?: OpenField | null;
}) {
  const { channel, onDashboard, mine, canWrite, known } = useAccess(teamId, session, me);
  const [starting, setStarting] = useState(false);
  const replying = mine && canWrite;
  // Nothing until it is known whose conversation this is and what the
  // reader may do: a line that is wrong for a moment reads as true.
  if (!session || !channel || me === null || !known) return null;

  return (
    <div
      className={
        pane
          ? "shrink-0 space-y-2 border-t border-rule bg-sheet pt-3"
          : "sticky bottom-[calc(3.5rem+env(safe-area-inset-bottom))] z-10 -mx-4 space-y-2 border-t border-rule bg-sheet px-4 pt-3 pb-3 md:bottom-0 md:-mx-0 md:px-0"
      }
    >
      {behind ? (
        <div className="flex justify-center">
          <Button variant="outline" size="sm" onClick={onJump}>
            New activity
            <ArrowDown aria-hidden className="size-3.5" />
          </Button>
        </div>
      ) : null}
      {replying ? (
        <Composer
          id={COMPOSER}
          teamId={teamId}
          writes={{ kind: "reply", sessionId }}
          label={field ? `Answer: ${field.label}` : "Reply"}
          placeholder={field ? `Answer: ${field.label}` : "Write a reply…"}
        />
      ) : starting ? (
        <Composer
          teamId={teamId}
          writes={{ kind: "start" }}
          label="Start a conversation"
          placeholder="Ask the team something…"
          autoFocus
        />
      ) : (
        <div className="flex flex-col gap-2 text-sm text-muted-foreground sm:flex-row sm:items-center sm:justify-between">
          <p>
            {onDashboard
              ? mine
                ? `Replying takes ${RUN_WRITE}.`
                : "Only the person this conversation is with writes in it."
              : `Replies to this conversation go through ${channel.name}.`}
          </p>
          {canWrite ? (
            <Button variant="outline" size="sm" onClick={() => setStarting(true)}>
              Start one on the dashboard
            </Button>
          ) : null}
        </div>
      )}
    </div>
  );
}

/** The dashboard's own channel: every team has one, made with the team. */
const DASHBOARD = "dashboard";

/** The reply box's id, which a field that opens moves focus to. */
const COMPOSER = "conversation-reply";

/** A run still at work or waiting on a person: what it shows now, it showed just now. */
function isAtWork(status: string | undefined): boolean {
  return status === "running" || status === "waiting";
}

/**
 * Who the reader is to this conversation: its channel, whether it is held on
 * the dashboard and is the reader's own, and whether they may write. Known
 * once the session, the reader, the channel and the permissions have all
 * loaded; until then nothing is offered and nothing is said about it.
 */
function useAccess(teamId: string, session: Session | null, me: string | null) {
  const permissions = usePermissions(teamId);
  const channels = useTeamChannels(teamId, Boolean(session?.channel_id));
  const channel = channels.data?.items.find((ch) => ch.id === session?.channel_id);
  const onDashboard = channel?.provider === DASHBOARD;
  return {
    channel,
    onDashboard,
    mine: onDashboard && me !== null && session?.user_id === me,
    canWrite: permissions.can(RUN_WRITE),
    known:
      session !== null &&
      me !== null &&
      !permissions.isPending &&
      (!session.channel_id || !channels.isPending),
  };
}

/**
 * How what runs show in this conversation is answered: by its person, in
 * their own dashboard conversation, with a tap; anyone else reads who
 * answers it, and where.
 */
function useSurfaces({
  teamId,
  sessionId,
  session,
  me,
  nameOf,
  conversation,
}: {
  teamId: string;
  sessionId: string;
  session: Session | null;
  me: string | null;
  nameOf: (userId: string) => string | null;
  conversation: Folded;
}): Surfaces {
  const { channel, onDashboard, mine, canWrite, known } = useAccess(teamId, session, me);
  const choosing = useChoose(teamId, sessionId, conversation.choices);
  const ended = atRest(conversation);
  return {
    ...choosing,
    known,
    ended,
    mine: mine && canWrite,
    where: channel && !onDashboard ? ` in ${placeOf(channel)}` : "",
    elsewhere: elsewhereText(
      { ...readerOf({ known, session, channel, onDashboard, mine, nameOf }), ended },
      RUN_WRITE,
    ),
  };
}

/**
 * How the tools' own screens (MCP Apps) in this conversation are used: drawn
 * for anyone who reads it, from the apps origin when this openarity has one;
 * what an app asks to do works only for the conversation's person, in their
 * own dashboard conversation.
 */
function useApps({
  teamId,
  sessionId,
  session,
  me,
  nameOf,
}: {
  teamId: string;
  sessionId: string;
  session: Session | null;
  me: string | null;
  nameOf: (userId: string) => string | null;
}): AppAccess {
  const config = useAuthConfig();
  const permissions = usePermissions(teamId);
  const { channel, onDashboard, mine, canWrite, known } = useAccess(teamId, session, me);
  return {
    pending: config.isPending,
    origin: config.data?.apps_origin ?? null,
    teamId,
    sessionId,
    known,
    mine: mine && canWrite,
    why: appReaderText(readerOf({ known, session, channel, onDashboard, mine, nameOf }), RUN_WRITE),
    canTurnOn: permissions.can(TEAM_SETTINGS),
    send: async (text) => {
      await sendSessionMessage(teamId, sessionId, { text, key: crypto.randomUUID() });
    },
  };
}

/** Who the reader is to a conversation, for what they read where they cannot act. */
function readerOf({
  known,
  session,
  channel,
  onDashboard,
  mine,
  nameOf,
}: {
  known: boolean;
  session: Session | null;
  channel: { provider: string; name: string } | undefined;
  onDashboard: boolean;
  mine: boolean;
  nameOf: (userId: string) => string | null;
}): Omit<Reader, "ended"> {
  return {
    known,
    held: heldOf(session, channel, onDashboard),
    place: channel ? placeOf(channel) : "",
    mine,
    owner: session?.user_id ? nameOf(session.user_id) : null,
  };
}

/** Where a conversation is held, as a reader is told it. */
function heldOf(
  session: Session | null,
  channel: { provider: string } | undefined,
  onDashboard: boolean,
): "nowhere" | "dashboard" | "channel" | "unknown" {
  if (!session?.channel_id) return "nowhere";
  if (!channel) return "unknown";
  return onDashboard ? "dashboard" : "channel";
}

/* ------------------------------------------------------------------- runs */

// Owned by the page rather than the tab, so the tab can show the count.
type RunsQuery = UseInfiniteQueryResult<InfiniteData<Page<Run>, unknown>, Error>;

/**
 * The session's runs: a switcher over the chosen one, which is the newest
 * unless the URL names another, and that run's trace under it.
 */
function Runs({
  teamId,
  sessionId,
  runs,
  selected,
  focusCall,
  onChanged,
  pane = false,
}: {
  teamId: string;
  sessionId: string;
  runs: RunsQuery;
  selected: string | null;
  /** A call in the selected run to open and scroll to. */
  focusCall?: string | undefined;
  onChanged: () => void;
  /** A pane of its own: the switcher stays, and the run scrolls under it. */
  pane?: boolean;
}) {
  const here = Route.useSearch();
  const canCancel = usePermissions(teamId).can(RUN_WRITE);
  const rows = runs.data?.pages.flatMap((p) => p.items) ?? [];
  const chosenId = selected ?? rows[0]?.id ?? null;
  const listed = rows.find((r) => r.id === chosenId);

  // A linked run that is not in the pages read so far is read on its own.
  const linked = useQuery({
    queryKey: ["runs", teamId, chosenId],
    queryFn: () => getRun(teamId, chosenId as string),
    enabled: runs.isSuccess && chosenId !== null && !listed,
  });
  const chosen: Run | undefined = listed ?? linked.data;
  const qc = useQueryClient();
  const changed = () => {
    onChanged();
    void qc.invalidateQueries({ queryKey: ["runs", teamId, chosenId] });
  };

  if (runs.isPending) {
    return (
      <div className="space-y-4" role="status" aria-label="Loading runs">
        <div className="space-y-1">
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
        </div>
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }
  if (runs.isError) {
    return (
      <ErrorState
        what="the runs"
        error={runs.error}
        onRetry={() => runs.refetch()}
        retrying={runs.isRefetching}
      />
    );
  }
  // A run linked to is looked for all the same: it may be in another conversation.
  if (rows.length === 0 && !selected) {
    return (
      <EmptyState
        title="No agent has run in this session."
        body="A run starts when an agent is asked to answer something said here."
      />
    );
  }

  return (
    <div className={pane ? "flex min-h-0 flex-1 flex-col gap-4" : "space-y-6"}>
      <RunSwitcher
        sessionId={sessionId}
        rows={rows}
        chosen={chosen}
        hasMore={Boolean(runs.hasNextPage)}
        loadingMore={runs.isFetchingNextPage}
        onLoadMore={async () =>
          (await runs.fetchNextPage()).data?.pages.flatMap((p) => p.items) ?? []
        }
      />

      {/* Keyed on the run, so another run opens at its top. */}
      <div
        key={chosenId ?? "none"}
        data-testid="run-pane"
        data-scroller={pane ? "" : undefined}
        className={pane ? "relative min-h-0 flex-1 overflow-y-auto pr-3" : undefined}
      >
        {chosen && chosen.session_id === sessionId ? (
          <RunDetail
            teamId={teamId}
            run={chosen}
            canCancel={canCancel}
            onChanged={changed}
            focusCall={focusCall}
          />
        ) : chosen ? (
          // Held in another conversation, as an old fire's run may be: it is read there.
          <Navigate
            to="/ui/sessions/$sessionId"
            params={{ sessionId: chosen.session_id }}
            search={here}
            replace
          />
        ) : linked.isError ? (
          <ErrorState
            what="that run"
            error={linked.error}
            onRetry={() => linked.refetch()}
            retrying={linked.isRefetching}
          />
        ) : (
          <div className="space-y-3">
            <Skeleton className="h-6 w-48" />
            <Skeleton className="h-32 w-full" />
          </div>
        )}
      </div>
    </div>
  );
}
