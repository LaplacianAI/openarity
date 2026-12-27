/**
 * Every call the dashboard makes, in the shape the brain actually serves.
 *
 * One function per endpoint, named after what it does rather than after the
 * HTTP verb, and no function here that has no endpoint behind it. The mock
 * layer this replaces had five — setup state, model gateways, demo data and a
 * reset — and every one of them was a screen with nothing underneath.
 */
import { ApiError, pageQuery, request } from "./client";
import { readFrames } from "./sse";
import type {
  AddBotRequest,
  AddedBot,
  Agent,
  AgentRequest,
  AppCallRequest,
  AppPage,
  Approval,
  ApprovalDecision,
  ApprovalRule,
  ApprovalRuleRequest,
  ApprovalSettings,
  ApprovalStatus,
  ApprovedSender,
  Attachment,
  AuthConfig,
  Blueprint,
  BlueprintChange,
  BlueprintDiscovered,
  BlueprintPlan,
  Bot,
  BuiltinSkillList,
  CallToolResult,
  ChainStopped,
  Channel,
  ChannelPairing,
  ChatPerson,
  CreateChannelRequest,
  CreatedChannel,
  CreateScheduleRequest,
  CreateWatcherRequest,
  DeviceChannel,
  DevicePass,
  Improvement,
  ImprovementDecision,
  ImprovementFilter,
  ImprovementReplayTrace,
  ImproverPass,
  KnownLine,
  LinkDeviceRequest,
  ListedAgent,
  ListedChannel,
  ListedSession,
  ListedSkill,
  MCPServer,
  MCPServerRequest,
  MCPTool,
  Member,
  MemberChange,
  Message,
  Page,
  PairChannelRequest,
  PendingSender,
  PeopleFilter,
  Person,
  Proposal,
  Run,
  RunEvent,
  RunFeedback,
  RunFeedbackRequest,
  RunRequest,
  RunStatus,
  Said,
  SayRequest,
  SayText,
  Schedule,
  ScheduledNews,
  ScheduleFire,
  SchedulePlacePage,
  SchedulePreview,
  ScheduleRun,
  ScheduleSettings,
  ScheduleStatus,
  ScheduleWhen,
  Session,
  SessionChain,
  SessionEnvelope,
  SessionFeedback,
  SessionStatus,
  Skill,
  Team,
  TeamGraph,
  TeamPendingSender,
  TeamPermissions,
  TeamSettings,
  TeamSettingsRequest,
  TeamSummary,
  ToolApproval,
  UpdateBotRequest,
  UpdateChannelRequest,
  UpdateScheduleRequest,
  UpdateWatcherRequest,
  User,
  Watcher,
  WatcherCheck,
  WatcherSecret,
  WatcherStatus,
  Whoami,
} from "./types";

/* ------------------------------------------------------------------- auth */

/** Public: this is what tells the app which login flow applies. */
export function fetchAuthConfig(signal?: AbortSignal): Promise<AuthConfig> {
  return request<AuthConfig>("/auth/config", { anonymous: true, ...(signal ? { signal } : {}) });
}

/** The current principal — the cheapest call that proves a token works. */
export function fetchWhoami(signal?: AbortSignal): Promise<Whoami> {
  return request<Whoami>("/whoami", signal ? { signal } : {});
}

/** Your own name; null goes back to the one your sign-in gives. */
export function updateWhoami(name: string | null): Promise<Whoami> {
  return request<Whoami>("/whoami", { method: "PATCH", body: { name } });
}

/* ------------------------------------------------------------------ teams */

export function listTeams(cursor?: string | null): Promise<Page<Team>> {
  return request<Page<Team>>(`/teams${pageQuery(cursor)}`);
}

export function getTeam(teamId: string): Promise<Team> {
  return request<Team>(`/teams/${encodeURIComponent(teamId)}`);
}

export function createTeam(name: string): Promise<Team> {
  return request<Team>("/teams", { method: "POST", body: { name } });
}

/** Super admins only. The brain ignores the flag for anyone else and lists their live teams. */
export function listDeletedTeams(cursor?: string | null): Promise<Page<Team>> {
  const query = pageQuery(cursor);
  return request<Page<Team>>(`/teams${query ? `${query}&` : "?"}deleted=true`);
}

/** Marks the team deleted; it can be restored until the brain purges it. */
export function deleteTeam(teamId: string): Promise<void> {
  return request<void>(`/teams/${teamId}`, { method: "DELETE" });
}

export function restoreTeam(teamId: string): Promise<Team> {
  return request<Team>(`/teams/${teamId}/restore`, { method: "POST" });
}

/* ---------------------------------------------------------------- members */

export function listMembers(teamId: string, cursor?: string | null): Promise<Page<Member>> {
  return request<Page<Member>>(`/teams/${teamId}/members${pageQuery(cursor)}`);
}

/**
 * A member is added by user id or by subject — the brain accepts either,
 * because the person inviting may know a colleague's login name before that
 * colleague has ever signed in and been given a row.
 */
export function addMember(
  teamId: string,
  who: { user_id: string } | { subject: string },
  role: string,
): Promise<Member> {
  return request<Member>(`/teams/${teamId}/members`, { method: "POST", body: { ...who, role } });
}

export function removeMember(teamId: string, userId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/members/${userId}`, { method: "DELETE" });
}

/** A role changed in place, or a channel user's name. The last admin keeps theirs (409). */
export function updateMember(teamId: string, userId: string, change: MemberChange): Promise<void> {
  return request<void>(`/teams/${teamId}/members/${userId}`, { method: "PATCH", body: change });
}

/* ------------------------------------------------------------------ users */

export function listUsers(cursor?: string | null): Promise<Page<User>> {
  return request<Page<User>>(`/users${pageQuery(cursor)}`);
}

/* --------------------------------------------------------------- channels */

export function listChannels(teamId: string, cursor?: string | null): Promise<Page<ListedChannel>> {
  return request<Page<ListedChannel>>(`/teams/${teamId}/channels${pageQuery(cursor)}`);
}

export function createChannel(
  teamId: string,
  channel: CreateChannelRequest,
): Promise<CreatedChannel> {
  return request<CreatedChannel>(`/teams/${teamId}/channels`, { method: "POST", body: channel });
}

/** Sets where a channel's replies go, or with null stops them. */
export function updateChannel(
  teamId: string,
  channelId: string,
  body: UpdateChannelRequest,
): Promise<Channel> {
  return request<Channel>(`/teams/${teamId}/channels/${channelId}`, { method: "PATCH", body });
}

/** Asks for the channel's number to be linked: by a QR code, or a code for `phone`. */
export function pairChannel(
  teamId: string,
  channelId: string,
  body: PairChannelRequest,
): Promise<ChannelPairing> {
  return request<ChannelPairing>(`/teams/${teamId}/channels/${channelId}/pairing`, {
    method: "POST",
    body,
  });
}

/** What linking the channel's number shows now. */
export function getChannelPairing(teamId: string, channelId: string): Promise<ChannelPairing> {
  return request<ChannelPairing>(`/teams/${teamId}/channels/${channelId}/pairing`);
}

export function deleteChannel(teamId: string, channelId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/channels/${channelId}`, { method: "DELETE" });
}

/* ---------------------------------------------------------------- devices */

/** Which of the caller's teams have the app, and whom they may call on each. One page. */
export function listMyDeviceChannels(signal?: AbortSignal): Promise<Page<DeviceChannel>> {
  return request<Page<DeviceChannel>>("/me/device-channels", signal ? { signal } : {});
}

/** Links the device the caller is at: its pass, for its app to trade for a key. */
export function linkDevice(
  teamId: string,
  channelId: string,
  device: LinkDeviceRequest,
): Promise<DevicePass> {
  return request<DevicePass>(`/teams/${teamId}/channels/${channelId}/devices`, {
    method: "POST",
    body: device,
  });
}

/* ------------------------------------------------------------------- bots */

export function listBots(
  teamId: string,
  channelId: string,
  cursor?: string | null,
): Promise<Page<Bot>> {
  return request<Page<Bot>>(`/teams/${teamId}/channels/${channelId}/bots${pageQuery(cursor)}`);
}

/** Adds a bot; a generated signing secret is in this answer and nowhere after. */
export function addBot(teamId: string, channelId: string, bot: AddBotRequest): Promise<AddedBot> {
  return request<AddedBot>(`/teams/${teamId}/channels/${channelId}/bots`, {
    method: "POST",
    body: bot,
  });
}

/** Changes what is sent; new credentials are checked with the platform first. */
export function updateBot(
  teamId: string,
  channelId: string,
  botId: string,
  body: UpdateBotRequest,
): Promise<AddedBot> {
  return request<AddedBot>(`/teams/${teamId}/channels/${channelId}/bots/${botId}`, {
    method: "PATCH",
    body,
  });
}

/** Removes a bot; the channel's first is refused (409) and goes only with the channel. */
export function removeBot(teamId: string, channelId: string, botId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/channels/${channelId}/bots/${botId}`, {
    method: "DELETE",
  });
}

/* ---------------------------------------------------------------- senders */

export function listPendingSenders(
  teamId: string,
  channelId: string,
  cursor?: string | null,
): Promise<Page<PendingSender>> {
  return request<Page<PendingSender>>(
    `/teams/${teamId}/channels/${channelId}/senders/pending${pageQuery(cursor)}`,
  );
}

export function listApprovedSenders(
  teamId: string,
  channelId: string,
  cursor?: string | null,
): Promise<Page<ApprovedSender>> {
  return request<Page<ApprovedSender>>(
    `/teams/${teamId}/channels/${channelId}/senders${pageQuery(cursor)}`,
  );
}

/**
 * Approving binds a sender to a user: the brain needs to know *whose* messages
 * these are, not merely that they are allowed. There is no reject endpoint —
 * a sender that is never approved never reaches an agent, so refusing is what
 * happens by not acting.
 */
/** Every channel's waiting senders as one queue, the longest waiting first. */
export function listTeamPendingSenders(
  teamId: string,
  cursor?: string | null,
  limit?: number,
): Promise<Page<TeamPendingSender>> {
  return request<Page<TeamPendingSender>>(
    `/teams/${teamId}/senders/pending${pageQuery(cursor, limit)}`,
  );
}

/**
 * Approving binds a sender to a member, or lets them in as someone new: a user
 * of their own with a role. Approving again moves them.
 */
export function approveSender(
  teamId: string,
  channelId: string,
  senderRef: string,
  as: Approval,
): Promise<void> {
  return request<void>(`/teams/${teamId}/channels/${channelId}/senders`, {
    method: "POST",
    body: { sender_ref: senderRef, ...as },
  });
}

export function removeSender(teamId: string, channelId: string, senderRef: string): Promise<void> {
  return request<void>(
    `/teams/${teamId}/channels/${channelId}/senders?ref=${encodeURIComponent(senderRef)}`,
    { method: "DELETE" },
  );
}

/** A page of the team's people, by name, narrowed by the filter; needs channel:read. */
export function listPeople(
  teamId: string,
  filter: PeopleFilter,
  cursor?: string | null,
): Promise<Page<Person>> {
  const q = new URLSearchParams(pageQuery(cursor, undefined, filter.q));
  if (filter.kind) q.set("kind", filter.kind);
  if (filter.channel) q.set("channel", filter.channel);
  return request<Page<Person>>(`/teams/${teamId}/people${queryOf(q)}`);
}

/** Each chat someone is in, by one of their entries; needs session:read_all. */
export function listChatsOf(
  teamId: string,
  personId: string,
  cursor?: string | null,
): Promise<Page<ChatPerson>> {
  const q = new URLSearchParams(pageQuery(cursor, 100));
  q.set("person", personId);
  return request<Page<ChatPerson>>(`/teams/${teamId}/chats/people${queryOf(q)}`);
}

/* ------------------------------------------------- what agents know of someone */

/** What agents know of someone, across the chats they are in; needs memory:read and session:read_all. */
export function listKnown(
  teamId: string,
  personId: string,
  cursor?: string | null,
): Promise<Page<KnownLine>> {
  const q = new URLSearchParams(pageQuery(cursor));
  q.set("about", personId);
  return request<Page<KnownLine>>(`/teams/${teamId}/memories${queryOf(q)}`);
}

/** What agents know of the reader; any member. */
export function listKnownOfMe(teamId: string, cursor?: string | null): Promise<Page<KnownLine>> {
  const q = new URLSearchParams(pageQuery(cursor));
  q.set("scope", "about");
  return request<Page<KnownLine>>(`/teams/${teamId}/me/memories${queryOf(q)}`);
}

/** Writes a line about someone, for the one chat the entry is in. */
export function addKnown(teamId: string, personId: string, text: string): Promise<void> {
  return request<void>(`/teams/${teamId}/memories`, {
    method: "POST",
    body: { scope: "about", person_id: personId, text },
  });
}

/** Changes a line, which is replaced by a new one agents do not change. */
export function editKnown(teamId: string, lineId: string, text: string): Promise<{ id: string }> {
  return request<{ id: string }>(`/teams/${teamId}/memories/${lineId}`, {
    method: "PATCH",
    body: { text },
  });
}

/** Takes a line out of use; restoreKnown brings it back. */
export function dropKnown(teamId: string, lineId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/memories/${lineId}`, { method: "DELETE" });
}

export function restoreKnown(teamId: string, lineId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/memories/${lineId}/restore`, { method: "POST" });
}

/** Deletes a line agents know of the reader, for good; any member. */
export function deleteKnownOfMe(teamId: string, lineId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/me/memories/${lineId}`, { method: "DELETE" });
}

function queryOf(q: URLSearchParams): string {
  const text = q.toString();
  return text ? `?${text}` : "";
}

/* --------------------------------------------------------------- sessions */

/** One session, as the lists return it. Somebody else's direct one is a 404. */
export function getSession(teamId: string, sessionId: string): Promise<Session> {
  return request(`/teams/${teamId}/sessions/${sessionId}`);
}

/** What a list of sessions may be narrowed to. Each array is "any of these". */
export type SessionFilter = {
  channelId?: string | null;
  status?: SessionStatus[];
  /** The status of each session's newest run; a session with no run matches none. */
  runStatus?: RunStatus[];
};

export function listSessions(
  teamId: string,
  cursor?: string | null,
  filter: SessionFilter = {},
): Promise<Page<ListedSession>> {
  const q = new URLSearchParams(pageQuery(cursor));
  if (filter.channelId) q.set("channel_id", filter.channelId);
  for (const s of filter.status ?? []) q.append("status", s);
  for (const s of filter.runStatus ?? []) q.append("run_status", s);
  return request<Page<ListedSession>>(`/teams/${teamId}/sessions${queryOf(q)}`);
}

export function listMessages(
  teamId: string,
  sessionId: string,
  cursor?: string | null,
): Promise<Page<Message>> {
  return request<Page<Message>>(
    `/teams/${teamId}/sessions/${sessionId}/messages${pageQuery(cursor)}`,
  );
}

export function listAttachments(
  teamId: string,
  sessionId: string,
  cursor?: string | null,
): Promise<Page<Attachment>> {
  return request<Page<Attachment>>(
    `/teams/${teamId}/sessions/${sessionId}/attachments${pageQuery(cursor)}`,
  );
}

/** An attachment's bytes. Saved by the caller, never opened in the page. */
export function downloadAttachment(
  teamId: string,
  sessionId: string,
  attachmentId: string,
  signal?: AbortSignal,
): Promise<Blob> {
  return request<Blob>(`/teams/${teamId}/sessions/${sessionId}/attachments/${attachmentId}`, {
    blob: true,
    ...(signal ? { signal } : {}),
  });
}

/* ------------------------------------------------------------------- runs */

export function listSessionRuns(
  teamId: string,
  sessionId: string,
  cursor?: string | null,
): Promise<Page<Run>> {
  return request<Page<Run>>(`/teams/${teamId}/sessions/${sessionId}/runs${pageQuery(cursor)}`);
}

/** The conversation's newest 50 chains of hand-overs and any older one at work, newest first, in one page. */
export function listSessionChains(teamId: string, sessionId: string): Promise<Page<SessionChain>> {
  return request<Page<SessionChain>>(`/teams/${teamId}/sessions/${sessionId}/chains`);
}

/** What the team's runs may be narrowed to. */
export type RunFilter = {
  status?: RunStatus[];
  /** Only runs created at or after this instant. */
  since?: Date | null;
  /** true for the hub's runs only, false for a named agent's only. */
  hub?: boolean | null;
  /** Only the team's builder's runs, or only the others. */
  builder?: boolean | null;
  limit?: number;
};

/** The team's top-level runs, newest first, wherever each was started. */
export function listTeamRuns(
  teamId: string,
  cursor?: string | null,
  filter: RunFilter = {},
): Promise<Page<Run>> {
  const q = new URLSearchParams(pageQuery(cursor, filter.limit));
  for (const s of filter.status ?? []) q.append("status", s);
  if (filter.since) q.set("since", filter.since.toISOString());
  if (filter.hub != null) q.set("hub", String(filter.hub));
  if (filter.builder != null) q.set("builder", String(filter.builder));
  return request<Page<Run>>(`/teams/${teamId}/runs${queryOf(q)}`);
}

/**
 * Starts a conversation on the dashboard, answered by the agent `say.agent_id`
 * names, or by the builder when `say.builder` is set.
 */
export function startConversation(
  teamId: string,
  say: SayText,
  files: File[] = [],
  onProgress?: Progress,
): Promise<Said> {
  return request<Said>(`/teams/${teamId}/sessions`, {
    method: "POST",
    ...sayBody(say, files, onProgress),
  });
}

/** Writes in the caller's own dashboard conversation. */
export function sendSessionMessage(
  teamId: string,
  sessionId: string,
  say: SayRequest,
  files: File[] = [],
  onProgress?: Progress,
): Promise<Said> {
  return request<Said>(`/teams/${teamId}/sessions/${sessionId}/messages`, {
    method: "POST",
    ...sayBody(say, files, onProgress),
  });
}

/**
 * An MCP App's page, as its run's call read it. Kept by its hash, so a page
 * once fetched is the same page for good.
 */
export function getSessionAppPage(
  teamId: string,
  sessionId: string,
  ref: string,
  signal?: AbortSignal,
): Promise<AppPage> {
  return request<AppPage>(
    `/teams/${teamId}/sessions/${sessionId}/apps/${ref}/page`,
    signal ? { signal } : {},
  );
}

/**
 * A tool an app's page asked for, called by the brain for the conversation's
 * person. The server's own answer, its errors included; a refusal throws.
 * The brain holds the answer open for up to 5 minutes 30 seconds.
 */
export function callSessionApp(
  teamId: string,
  sessionId: string,
  ref: string,
  call: AppCallRequest,
  signal?: AbortSignal,
): Promise<CallToolResult> {
  return request<CallToolResult>(`/teams/${teamId}/sessions/${sessionId}/apps/${ref}/calls`, {
    method: "POST",
    body: call,
    ...(signal ? { signal } : {}),
  });
}

/** The nil UUID: what `message_id` is when the brain refused a choice and stored nothing. */
const NOTHING_STORED = "00000000-0000-0000-0000-000000000000";

/** Whether the brain stored what was sent; a refused choice is answered with nothing stored. */
export function stored(said: Said): boolean {
  return said.message_id !== NOTHING_STORED;
}

/** How much of an upload has gone: bytes sent of the body's total. */
export type Progress = (sent: number, total: number) => void;

/**
 * A message as JSON, or as a form when files go with it. The brain reads a
 * form's parts in order, so the text and key come first: words it refuses are
 * refused before any file has been stored.
 */
function sayBody(
  say: SayRequest,
  files: File[],
  onProgress?: Progress,
): { body: SayRequest } | { upload: FormData; onProgress?: Progress } {
  // A choice comes alone: it never carries files.
  if (files.length === 0 || "choice" in say) return { body: say };
  const form = new FormData();
  form.append("text", say.text);
  form.append("key", say.key);
  if (say.builder) form.append("builder", "true");
  if (say.agent_id) form.append("agent_id", say.agent_id);
  for (const f of files) form.append("files", f, f.name);
  return onProgress ? { upload: form, onProgress } : { upload: form };
}

/** The kinds a session's stream sends that the dashboard reads; anything else is "other". */
const SESSION_KINDS = new Set([
  "message",
  "message_consumed",
  "run_started",
  "step_started",
  "text_message_chunk",
  "reasoning_message_chunk",
  "tool_call_chunk",
  "tool_call_result",
  "run_finished",
  "approval_requested",
  "approval_decided",
  "run_waiting",
  "file_sent",
  "said",
  "asked",
  "answered",
  "ui",
  "app",
  "app_called",
]);

/**
 * Follows a session's stream from after `from` (every frame when null), as
 * long as signal lasts: the stream never ends by itself. A dropped
 * connection or a 5xx is followed again from the last frame seen, waiting
 * twice as long each time nothing was read in between, and given up on after
 * FOLLOW_ATTEMPTS; a refusal (4xx) ends it at once. onWaiting says when it is
 * waiting to reconnect, and when it is reading again.
 */
export async function followSessionEvents(
  teamId: string,
  sessionId: string,
  onEvent: (event: SessionEnvelope) => void,
  signal: AbortSignal,
  from: number | null = null,
  onWaiting: (waiting: boolean) => void = () => {},
): Promise<void> {
  let after: number | null = from;
  let failures = 0;
  while (!signal.aborted) {
    const query: string = after === null ? "" : `?after=${after}`;
    try {
      const body: ReadableStream<Uint8Array> = await request(
        `/teams/${teamId}/sessions/${sessionId}/events${query}`,
        { stream: true, signal },
      );
      onWaiting(false);
      for await (const frame of readFrames(body, signal)) {
        failures = 0;
        const seq = Number(frame.id);
        if (frame.id === null || !Number.isInteger(seq)) continue;
        after = seq;
        onEvent(sessionEnvelope(seq, frame.event, parseData(frame.data)));
      }
    } catch (err) {
      if (signal.aborted) return;
      if (err instanceof ApiError && err.status < 500) throw err;
      failures += 1;
      if (failures >= FOLLOW_ATTEMPTS) throw err;
    }
    if (signal.aborted) return;
    onWaiting(true);
    const wait = RESUME_AFTER_MS * 2 ** Math.max(failures - 1, 0);
    await pause(Math.min(wait, RESUME_AT_MOST_MS), signal);
  }
}

function sessionEnvelope(seq: number, kind: string, data: unknown): SessionEnvelope {
  if (SESSION_KINDS.has(kind) && data !== null && typeof data === "object") {
    return { seq, kind, data } as SessionEnvelope;
  }
  return { seq, kind: "other", name: kind, data };
}

/**
 * Queues a run and answers with it as it now is, before it has done
 * anything; its events say what it does. With no agent, the team's hub
 * answers.
 */
export function startRun(teamId: string, run: RunRequest): Promise<Run> {
  return request<Run>(`/teams/${teamId}/runs`, { method: "POST", body: run });
}

/** One run, wherever it was started — what a link to a run's trace reads. */
export function getRun(teamId: string, runId: string): Promise<Run> {
  return request<Run>(`/teams/${teamId}/runs/${runId}`);
}

export function cancelRun(teamId: string, runId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/runs/${runId}/cancel`, { method: "POST" });
}

/**
 * Stops the whole chain of hand-overs a run is in, not the run alone. Needs
 * run:write; 409 when nothing of it is left to stop.
 */
export function stopChain(teamId: string, runId: string): Promise<ChainStopped> {
  return request<ChainStopped>(`/teams/${teamId}/runs/${runId}/cancel?chain=true`, {
    method: "POST",
  });
}

/**
 * Give or change your 👍/👎 on a top-level run's answer. Needs run:write; the
 * brain answers 409 with its reason for a delegate's run or when the team has
 * improvement off.
 */
export function giveRunFeedback(
  teamId: string,
  runId: string,
  feedback: RunFeedbackRequest,
): Promise<RunFeedback> {
  return request<RunFeedback>(`/teams/${teamId}/runs/${runId}/feedback`, {
    method: "PUT",
    body: feedback,
  });
}

/** Remove your 👍/👎 on a run; removing none answers 204 too. */
export function clearRunFeedback(teamId: string, runId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/runs/${runId}/feedback`, { method: "DELETE" });
}

/** The caller's own 👍/👎 on every run of a session, in one request. */
export function getSessionFeedback(teamId: string, sessionId: string): Promise<SessionFeedback> {
  return request<SessionFeedback>(`/teams/${teamId}/sessions/${sessionId}/feedback`);
}

/** How long to wait before following a stream again that closed early. */
export const RESUME_AFTER_MS = 1000;

/** The longest wait between two tries at a stream that keeps dropping. */
const RESUME_AT_MOST_MS = 15_000;

/**
 * How many tries in a row may fail, with nothing read between them, before
 * following gives up and says so.
 */
export const FOLLOW_ATTEMPTS = 5;

/**
 * Follows a run's events until the brain sends `end` or `signal` aborts,
 * calling `onEvent` for each, `end` included. A stream that closes without
 * `end` was cut, not finished, so it is followed again from the last event
 * seen — the brain replays nothing twice.
 *
 * A connection that drops, or a brain that answers 5xx, is tried again the
 * same way, waiting twice as long each time nothing was read in between, and
 * given up on after FOLLOW_ATTEMPTS. A refusal (4xx) ends it at once: trying
 * again cannot change it.
 */
export async function followRunEvents(
  teamId: string,
  runId: string,
  onEvent: (event: RunEvent) => void,
  signal: AbortSignal,
  from: number | null = null,
): Promise<void> {
  let after: number | null = from;
  let failures = 0;
  while (!signal.aborted) {
    const query: string = after === null ? "" : `?after=${after}`;
    try {
      const body: ReadableStream<Uint8Array> = await request(
        `/teams/${teamId}/runs/${runId}/events${query}`,
        { stream: true, signal },
      );
      for await (const frame of readFrames(body, signal)) {
        failures = 0;
        const seq: number | null = frame.id === null ? null : Number(frame.id);
        if (seq !== null && Number.isInteger(seq)) after = seq;
        onEvent({ seq, kind: frame.event, data: parseData(frame.data) });
        if (frame.event === "end") return;
      }
    } catch (err) {
      if (signal.aborted) return;
      if (err instanceof ApiError && err.status < 500) throw err;
      failures += 1;
      if (failures >= FOLLOW_ATTEMPTS) throw err;
    }
    const wait = RESUME_AFTER_MS * 2 ** Math.max(failures - 1, 0);
    await pause(Math.min(wait, RESUME_AT_MOST_MS), signal);
  }
}

function parseData(raw: string): unknown {
  try {
    return JSON.parse(raw);
  } catch {
    return raw;
  }
}

function pause(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, ms);
    signal.addEventListener(
      "abort",
      () => {
        clearTimeout(timer);
        resolve();
      },
      { once: true },
    );
  });
}

/* ------------------------------------------------------------ permissions */

/**
 * What the caller may do in a team, so a screen offers only what the brain
 * will allow. Every route still checks for itself.
 */
export function getPermissions(teamId: string, signal?: AbortSignal): Promise<TeamPermissions> {
  return request<TeamPermissions>(`/teams/${teamId}/permissions`, signal ? { signal } : {});
}

/* ----------------------------------------------------------------- skills */

/** search narrows the list to names containing q, a page of limit at a time. */
export function listSkills(
  teamId: string,
  cursor?: string | null,
  search?: Search,
  signal?: AbortSignal,
): Promise<Page<ListedSkill>> {
  return request<Page<ListedSkill>>(
    `/teams/${teamId}/skills${pageQuery(cursor, search?.limit, search?.q)}`,
    signal ? { signal } : {},
  );
}

export function getSkill(teamId: string, skillId: string): Promise<Skill> {
  return request<Skill>(`/teams/${teamId}/skills/${skillId}`);
}

/**
 * A folder is sent as one `files` part per file, named by its path inside
 * the folder — what the brain reads — and a zip is sent as it is.
 */
export function uploadSkill(teamId: string, upload: SkillUpload): Promise<Skill> {
  return request<Skill>(`/teams/${teamId}/skills`, { method: "POST", upload: skillBody(upload) });
}

/** A new version of a skill, uploaded as a whole; it keeps its id and grants. */
export function replaceSkill(teamId: string, skillId: string, upload: SkillUpload): Promise<Skill> {
  return request<Skill>(`/teams/${teamId}/skills/${skillId}`, {
    method: "PUT",
    upload: skillBody(upload),
  });
}

export function importSkill(teamId: string, source: string): Promise<Skill> {
  return request<Skill>(`/teams/${teamId}/skills/import`, { method: "POST", body: { source } });
}

/** The skills this brain ships; a team adds one by importing its source. */
export function listBuiltinSkills(teamId: string): Promise<BuiltinSkillList> {
  return request<BuiltinSkillList>(`/teams/${teamId}/skills/builtin`);
}

/** How many pages listAllSkills reads at most: 5,000 skills, past any real team. */
const ALL_SKILLS_PAGES = 50;

/**
 * Every one of the team's skills, page by page at the brain's largest page:
 * for an answer about the whole team, which one page cannot give. It stops
 * when signal is aborted, and refuses a list longer than ALL_SKILLS_PAGES
 * rather than read without end.
 */
export async function listAllSkills(teamId: string, signal?: AbortSignal): Promise<ListedSkill[]> {
  const all: ListedSkill[] = [];
  let cursor: string | null = null;
  for (let read = 0; read < ALL_SKILLS_PAGES; read++) {
    const page: Page<ListedSkill> = await listSkills(teamId, cursor, { limit: 100 }, signal);
    all.push(...page.items);
    cursor = page.next_cursor ?? null;
    if (!cursor) return all;
  }
  throw new Error(`the team's skills run past ${ALL_SKILLS_PAGES} pages`);
}

export function syncSkill(teamId: string, skillId: string): Promise<Skill> {
  return request<Skill>(`/teams/${teamId}/skills/${skillId}/sync`, { method: "POST" });
}

export function deleteSkill(teamId: string, skillId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/skills/${skillId}`, { method: "DELETE" });
}

/** Either a zip, or the files of a folder each with the path they sit at. */
export type SkillUpload = { zip: File } | { files: { path: string; file: File }[] };

export function skillBody(upload: SkillUpload): FormData | File {
  if ("zip" in upload) return upload.zip;
  const form = new FormData();
  for (const { path, file } of upload.files) form.append("files", file, path);
  return form;
}

/* ----------------------------------------------------------------- agents */

/** search narrows the list to names containing q, a page of limit at a time. */
export function listAgents(
  teamId: string,
  cursor?: string | null,
  search?: Search,
): Promise<Page<ListedAgent>> {
  return request<Page<ListedAgent>>(
    `/teams/${teamId}/agents${pageQuery(cursor, search?.limit, search?.q)}`,
  );
}

export function getAgent(teamId: string, agentId: string): Promise<Agent> {
  return request<Agent>(`/teams/${teamId}/agents/${agentId}`);
}

export function createAgent(teamId: string, agent: AgentRequest): Promise<Agent> {
  return request<Agent>(`/teams/${teamId}/agents`, { method: "POST", body: agent });
}

/** Whole, like the CLI's replace: a grant the request does not name is revoked. */
export function replaceAgent(teamId: string, agentId: string, agent: AgentRequest): Promise<Agent> {
  return request<Agent>(`/teams/${teamId}/agents/${agentId}`, { method: "PUT", body: agent });
}

export function deleteAgent(teamId: string, agentId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/agents/${agentId}`, { method: "DELETE" });
}

/* ------------------------------------------------------------ mcp servers */

/** search narrows the list to names containing q, a page of limit at a time. */
export function listMCPServers(
  teamId: string,
  cursor?: string | null,
  search?: Search,
): Promise<Page<MCPServer>> {
  return request<Page<MCPServer>>(
    `/teams/${teamId}/mcp-servers${pageQuery(cursor, search?.limit, search?.q)}`,
  );
}

export function createMCPServer(teamId: string, server: MCPServerRequest): Promise<MCPServer> {
  return request<MCPServer>(`/teams/${teamId}/mcp-servers`, { method: "POST", body: server });
}

export function replaceMCPServer(
  teamId: string,
  serverId: string,
  server: MCPServerRequest,
): Promise<MCPServer> {
  return request<MCPServer>(`/teams/${teamId}/mcp-servers/${serverId}`, {
    method: "PUT",
    body: server,
  });
}

export function deleteMCPServer(teamId: string, serverId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/mcp-servers/${serverId}`, { method: "DELETE" });
}

export function getMCPServer(teamId: string, serverId: string): Promise<MCPServer> {
  return request<MCPServer>(`/teams/${teamId}/mcp-servers/${serverId}`);
}

/** The loops an agent's pattern may name: short, sorted, and always whole. */
export function listLoops(teamId: string): Promise<{ items: { name: string }[] }> {
  return request<{ items: { name: string }[] }>(`/teams/${teamId}/loops`);
}

export type Search = { q?: string; limit?: number };

export function listMCPTools(teamId: string, serverId: string): Promise<{ items: MCPTool[] }> {
  return request<{ items: MCPTool[] }>(`/teams/${teamId}/mcp-servers/${serverId}/tools`);
}

/**
 * Writes the team's MCP secret <name> with exactly these keys, so a server
 * names one as name#key. The values go to the secret store and never come
 * back. A write replaces the keys the secret held: send them all at once.
 */
export function putMCPSecret(
  teamId: string,
  name: string,
  values: Record<string, string>,
): Promise<void> {
  return request<void>(`/teams/${teamId}/mcp-secrets/${encodeURIComponent(name)}`, {
    method: "PUT",
    body: { values },
  });
}

/** Begins a sign-in: the address to send the browser to, which comes back to /oauth/mcp/callback. */
export function startMCPServerOAuth(
  teamId: string,
  serverId: string,
): Promise<{ authorize_url: string }> {
  return request<{ authorize_url: string }>(
    `/teams/${teamId}/mcp-servers/${serverId}/oauth/start`,
    {
      method: "POST",
    },
  );
}

/** Ends a server's sign-in: its tokens deleted, and revoked where it was made. */
export function disconnectMCPServerOAuth(teamId: string, serverId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/mcp-servers/${serverId}/oauth`, { method: "DELETE" });
}

/** Forgets the client openarity registered for a server, and the sign-in made with it. */
export function forgetMCPServerOAuthRegistration(teamId: string, serverId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/mcp-servers/${serverId}/oauth/registration`, {
    method: "DELETE",
  });
}

export function discoverMCPServer(teamId: string, serverId: string): Promise<{ items: MCPTool[] }> {
  return request<{ items: MCPTool[] }>(`/teams/${teamId}/mcp-servers/${serverId}/discover`, {
    method: "POST",
  });
}

/* ------------------------------------------------------------------ graph */

export function getGraph(teamId: string, limit: number, signal?: AbortSignal): Promise<TeamGraph> {
  return request<TeamGraph>(`/teams/${teamId}/graph?limit=${limit}`, signal ? { signal } : {});
}

export function getTeamSummary(teamId: string): Promise<TeamSummary> {
  return request<TeamSummary>(`/teams/${teamId}/summary`);
}

export function getTeamSettings(teamId: string): Promise<TeamSettings> {
  return request<TeamSettings>(`/teams/${teamId}/settings`);
}

export function saveTeamSettings(
  teamId: string,
  settings: TeamSettingsRequest,
): Promise<TeamSettings> {
  return request<TeamSettings>(`/teams/${teamId}/settings`, { method: "PUT", body: settings });
}

/* ------------------------------------------------------------- blueprints */

/** A read: what applying the blueprint would change. */
export function planBlueprint(teamId: string, blueprint: Blueprint): Promise<BlueprintPlan> {
  return request<BlueprintPlan>(`/teams/${teamId}/blueprints/plan`, {
    method: "POST",
    body: blueprint,
  });
}

/**
 * Applies the plan with that digest. The brain answers a plan, not a
 * sentence, when it will not: 422 when the plan has refusals and 409 when the
 * team changed since it was shown. Both come back as the new plan to show; a
 * plain-text 409 (a name taken while applying) stays an error.
 */
type BlueprintApplied = { changes: BlueprintChange[]; discovered: BlueprintDiscovered[] };

export type Applied =
  | { kind: "applied"; changes: BlueprintChange[]; discovered: BlueprintDiscovered[] }
  | { kind: "refused" | "changed"; plan: BlueprintPlan };

export async function applyBlueprint(
  teamId: string,
  blueprint: Blueprint,
  digest: string,
): Promise<Applied> {
  try {
    const out = await request<BlueprintApplied>(`/teams/${teamId}/blueprints/apply`, {
      method: "POST",
      body: { blueprint, plan_digest: digest },
    });
    return { kind: "applied", changes: out.changes, discovered: out.discovered };
  } catch (err) {
    const plan = err instanceof ApiError ? planIn(err) : null;
    if (!plan) throw err;
    return { kind: (err as ApiError).status === 422 ? "refused" : "changed", plan };
  }
}

/** The builder's proposals in one conversation, newest first. */
export function listProposals(teamId: string, sessionId: string): Promise<Page<Proposal>> {
  return request<Page<Proposal>>(
    `/teams/${teamId}/proposals?session=${encodeURIComponent(sessionId)}&limit=100`,
  );
}

/** The team's newest proposals, every conversation the caller can see. */
export function listTeamProposals(teamId: string): Promise<Page<Proposal>> {
  return request<Page<Proposal>>(`/teams/${teamId}/proposals?limit=50`);
}

/** One proposal; an open one's plan is made now, as the caller. */
export function getProposal(teamId: string, proposalId: string): Promise<Proposal> {
  return request<Proposal>(`/teams/${teamId}/proposals/${proposalId}`);
}

/**
 * Applies a proposal as the caller, exactly the plan with that digest, as
 * applyBlueprint does. A plain-text 409 (applied or superseded meanwhile)
 * stays an error, with the brain's sentence.
 */
export async function applyProposal(
  teamId: string,
  proposalId: string,
  digest: string,
): Promise<Applied> {
  try {
    const out = await request<BlueprintApplied>(`/teams/${teamId}/proposals/${proposalId}/apply`, {
      method: "POST",
      body: { plan_digest: digest },
    });
    return { kind: "applied", changes: out.changes, discovered: out.discovered };
  } catch (err) {
    const plan = err instanceof ApiError ? planIn(err) : null;
    if (!plan) throw err;
    return { kind: (err as ApiError).status === 422 ? "refused" : "changed", plan };
  }
}

function planIn(err: ApiError): BlueprintPlan | null {
  if (err.status !== 409 && err.status !== 422) return null;
  try {
    const plan = JSON.parse(err.message) as BlueprintPlan;
    return Array.isArray(plan.changes) && typeof plan.digest === "string" ? plan : null;
  } catch {
    return null;
  }
}

/* ---------------------------------------------------------- tool approvals */

/** Newest first. Needs approval:read; a request shows only where its run does. */
export function listToolApprovals(
  teamId: string,
  filter: { status?: ApprovalStatus[]; run?: string } = {},
  cursor?: string | null,
  signal?: AbortSignal,
): Promise<Page<ToolApproval>> {
  const params = new URLSearchParams();
  for (const s of filter.status ?? []) params.append("status", s);
  if (filter.run) params.set("run", filter.run);
  if (cursor) params.set("cursor", cursor);
  const query = params.toString();
  return request<Page<ToolApproval>>(
    `/teams/${teamId}/approvals${query ? `?${query}` : ""}`,
    signal ? { signal } : {},
  );
}

export function getToolApproval(
  teamId: string,
  approvalId: string,
  signal?: AbortSignal,
): Promise<ToolApproval> {
  return request<ToolApproval>(
    `/teams/${teamId}/approvals/${approvalId}`,
    signal ? { signal } : {},
  );
}

/** A 409 carries the request as it now stands, as JSON in the error's message. */
export function decideToolApproval(
  teamId: string,
  approvalId: string,
  decision: ApprovalDecision,
): Promise<ToolApproval> {
  return request<ToolApproval>(`/teams/${teamId}/approvals/${approvalId}/decision`, {
    method: "POST",
    body: decision,
  });
}

export function getApprovalSettings(teamId: string): Promise<ApprovalSettings> {
  return request<ApprovalSettings>(`/teams/${teamId}/approval-settings`);
}

export function saveApprovalSettings(
  teamId: string,
  settings: ApprovalSettings,
): Promise<ApprovalSettings> {
  return request<ApprovalSettings>(`/teams/${teamId}/approval-settings`, {
    method: "PUT",
    body: settings,
  });
}

export function listApprovalRules(teamId: string): Promise<{ items: ApprovalRule[] }> {
  return request<{ items: ApprovalRule[] }>(`/teams/${teamId}/approval-rules`);
}

export function createApprovalRule(
  teamId: string,
  rule: ApprovalRuleRequest,
): Promise<ApprovalRule> {
  return request<ApprovalRule>(`/teams/${teamId}/approval-rules`, { method: "POST", body: rule });
}

export function deleteApprovalRule(teamId: string, ruleId: string): Promise<void> {
  return request<void>(`/teams/${teamId}/approval-rules/${ruleId}`, { method: "DELETE" });
}

/** Whether the server's own read-only hints may let its tools past approvals. */
export function setServerTrustHints(
  teamId: string,
  serverId: string,
  trust: boolean,
): Promise<MCPServer> {
  return request<MCPServer>(`/teams/${teamId}/mcp-servers/${serverId}/trust-hints`, {
    method: "PUT",
    body: { trust },
  });
}

/** Whether the server's tools may show their own pages (MCP Apps) on the dashboard. */
export function setServerApps(teamId: string, serverId: string, apps: boolean): Promise<MCPServer> {
  return request<MCPServer>(`/teams/${teamId}/mcp-servers/${serverId}/apps`, {
    method: "PUT",
    body: { apps },
  });
}

/* ------------------------------------------------------------ improvements */

/**
 * Newest first. Waiting, rejected and withdrawn need improvement:approve; a
 * member may ask only for applied and reverted.
 */
export function listImprovements(
  teamId: string,
  filter: { status?: ImprovementFilter[]; agent?: string; q?: string; limit?: number } = {},
  cursor?: string | null,
  signal?: AbortSignal,
): Promise<Page<Improvement>> {
  const params = new URLSearchParams();
  for (const s of filter.status ?? []) params.append("status", s);
  if (filter.agent) params.set("agent", filter.agent);
  if (filter.q?.trim()) params.set("q", filter.q.trim());
  if (filter.limit) params.set("limit", String(filter.limit));
  if (cursor) params.set("cursor", cursor);
  const query = params.toString();
  return request<Page<Improvement>>(
    `/teams/${teamId}/improvements${query ? `?${query}` : ""}`,
    signal ? { signal } : {},
  );
}

export function getImprovement(
  teamId: string,
  proposalId: string,
  signal?: AbortSignal,
): Promise<Improvement> {
  return request<Improvement>(
    `/teams/${teamId}/improvements/${proposalId}`,
    signal ? { signal } : {},
  );
}

/** One try of a proposal on a past run: each call as it was served, and the answer. */
export function getImprovementReplay(
  teamId: string,
  proposalId: string,
  runId: string,
  signal?: AbortSignal,
): Promise<ImprovementReplayTrace> {
  return request<ImprovementReplayTrace>(
    `/teams/${teamId}/improvements/${proposalId}/replays/${runId}`,
    signal ? { signal } : {},
  );
}

/** A 409 is an ApiError whose message is the brain's reason, as plain text. */
export function decideImprovement(
  teamId: string,
  proposalId: string,
  decision: ImprovementDecision,
): Promise<Improvement> {
  return request<Improvement>(`/teams/${teamId}/improvements/${proposalId}/decision`, {
    method: "POST",
    body: decision,
  });
}

/**
 * The improver's passes, newest first. Needs improvement:approve; anyone else
 * is refused with a 403.
 */
export function listImproverPasses(
  teamId: string,
  filter: { agent?: string; limit?: number } = {},
  cursor?: string | null,
  signal?: AbortSignal,
): Promise<Page<ImproverPass>> {
  const params = new URLSearchParams();
  if (filter.agent) params.set("agent", filter.agent);
  if (filter.limit) params.set("limit", String(filter.limit));
  if (cursor) params.set("cursor", cursor);
  const query = params.toString();
  return request<Page<ImproverPass>>(
    `/teams/${teamId}/improvements/passes${query ? `?${query}` : ""}`,
    signal ? { signal } : {},
  );
}

/* ------------------------------------------------- schedules and watchers */

function listQuery(
  filter: { status?: string[]; all?: boolean },
  cursor?: string | null,
  limit?: number,
): string {
  const params = new URLSearchParams();
  for (const st of filter.status ?? []) params.append("status", st);
  if (filter.all) params.set("all", "true");
  if (cursor) params.set("cursor", cursor);
  if (limit) params.set("limit", String(limit));
  const query = params.toString();
  return query ? `?${query}` : "";
}

/** The caller's own, or with `all` everyone's, which takes schedule:manage. */
export function listSchedules(
  teamId: string,
  filter: { status?: ScheduleStatus[]; all?: boolean } = {},
  cursor?: string | null,
  signal?: AbortSignal,
): Promise<Page<Schedule>> {
  return request<Page<Schedule>>(
    `/teams/${teamId}/schedules${listQuery(filter, cursor)}`,
    signal ? { signal } : {},
  );
}

export function getSchedule(teamId: string, id: string, signal?: AbortSignal): Promise<Schedule> {
  return request<Schedule>(`/teams/${teamId}/schedules/${id}`, signal ? { signal } : {});
}

export function createSchedule(teamId: string, body: CreateScheduleRequest): Promise<Schedule> {
  return request<Schedule>(`/teams/${teamId}/schedules`, { method: "POST", body });
}

export function updateSchedule(
  teamId: string,
  id: string,
  body: UpdateScheduleRequest,
): Promise<Schedule> {
  return request<Schedule>(`/teams/${teamId}/schedules/${id}`, { method: "PATCH", body });
}

/** Its conversation and runs are kept. */
export function deleteSchedule(teamId: string, id: string): Promise<void> {
  return request<void>(`/teams/${teamId}/schedules/${id}`, { method: "DELETE" });
}

export function confirmSchedule(teamId: string, id: string): Promise<Schedule> {
  return request<Schedule>(`/teams/${teamId}/schedules/${id}/confirm`, { method: "POST" });
}

/** Runs it now, once, without moving its next time. */
export function runSchedule(teamId: string, id: string): Promise<ScheduleRun> {
  return request<ScheduleRun>(`/teams/${teamId}/schedules/${id}/run`, { method: "POST" });
}

export function takeOverSchedule(teamId: string, id: string): Promise<Schedule> {
  return request<Schedule>(`/teams/${teamId}/schedules/${id}/take-over`, { method: "POST" });
}

export function listScheduleFires(
  teamId: string,
  id: string,
  cursor?: string | null,
  signal?: AbortSignal,
): Promise<Page<ScheduleFire>> {
  return request<Page<ScheduleFire>>(
    `/teams/${teamId}/schedules/${id}/fires${pageQuery(cursor)}`,
    signal ? { signal } : {},
  );
}

/** The next three times a rule would fire, and the zone they are read in. */
export function previewSchedule(
  teamId: string,
  body: { when: ScheduleWhen; timezone?: string },
  signal?: AbortSignal,
): Promise<SchedulePreview> {
  return request<SchedulePreview>(`/teams/${teamId}/schedules/preview`, {
    method: "POST",
    body,
    ...(signal ? { signal } : {}),
  });
}

export function listWatchers(
  teamId: string,
  filter: { status?: WatcherStatus[]; all?: boolean } = {},
  cursor?: string | null,
  signal?: AbortSignal,
): Promise<Page<Watcher>> {
  return request<Page<Watcher>>(
    `/teams/${teamId}/watchers${listQuery(filter, cursor)}`,
    signal ? { signal } : {},
  );
}

export function getWatcher(teamId: string, id: string, signal?: AbortSignal): Promise<Watcher> {
  return request<Watcher>(`/teams/${teamId}/watchers/${id}`, signal ? { signal } : {});
}

/** A webhook watcher's answer carries its secret, this once. */
export function createWatcher(teamId: string, body: CreateWatcherRequest): Promise<Watcher> {
  return request<Watcher>(`/teams/${teamId}/watchers`, { method: "POST", body });
}

export function updateWatcher(
  teamId: string,
  id: string,
  body: UpdateWatcherRequest,
): Promise<Watcher> {
  return request<Watcher>(`/teams/${teamId}/watchers/${id}`, { method: "PATCH", body });
}

export function deleteWatcher(teamId: string, id: string): Promise<void> {
  return request<void>(`/teams/${teamId}/watchers/${id}`, { method: "DELETE" });
}

export function confirmWatcher(teamId: string, id: string): Promise<Watcher> {
  return request<Watcher>(`/teams/${teamId}/watchers/${id}/confirm`, { method: "POST" });
}

/** Has a page or feed watcher look now; it runs only if something changed. */
export function checkWatcherNow(teamId: string, id: string): Promise<Watcher> {
  return request<Watcher>(`/teams/${teamId}/watchers/${id}/run`, { method: "POST" });
}

export function takeOverWatcher(teamId: string, id: string): Promise<Watcher> {
  return request<Watcher>(`/teams/${teamId}/watchers/${id}/take-over`, { method: "POST" });
}

/** A new secret for a webhook watcher; the old one stops working at once. */
export function rollWatcherSecret(teamId: string, id: string): Promise<WatcherSecret> {
  return request<WatcherSecret>(`/teams/${teamId}/watchers/${id}/secret`, { method: "POST" });
}

export function listWatcherChecks(
  teamId: string,
  id: string,
  cursor?: string | null,
  signal?: AbortSignal,
): Promise<Page<WatcherCheck>> {
  return request<Page<WatcherCheck>>(
    `/teams/${teamId}/watchers/${id}/checks${pageQuery(cursor)}`,
    signal ? { signal } : {},
  );
}

/**
 * Where the caller may have one answer: chats, channels and their direct
 * messages. With an agent, where that one can: it speaks through its own bot.
 */
export function listScheduleTargets(
  teamId: string,
  filter: { q?: string; kind?: "chat" | "channel" | "direct"; agentId?: string } = {},
  cursor?: string | null,
  signal?: AbortSignal,
): Promise<SchedulePlacePage> {
  const params = new URLSearchParams();
  if (filter.q?.trim()) params.set("q", filter.q.trim());
  if (filter.kind) params.set("kind", filter.kind);
  if (filter.agentId) params.set("agent_id", filter.agentId);
  if (cursor) params.set("cursor", cursor);
  const query = params.toString();
  return request<SchedulePlacePage>(
    `/teams/${teamId}/schedule-targets${query ? `?${query}` : ""}`,
    signal ? { signal } : {},
  );
}

export function getScheduledNews(teamId: string, signal?: AbortSignal): Promise<ScheduledNews> {
  return request<ScheduledNews>(`/teams/${teamId}/scheduled/news`, signal ? { signal } : {});
}

/** Marks what one schedule or watcher did as seen. */
export function markScheduledNewsSeen(
  teamId: string,
  which: { schedule_id: string } | { watcher_id: string },
): Promise<void> {
  return request<void>(`/teams/${teamId}/scheduled/news/seen`, { method: "POST", body: which });
}

export function getScheduleSettings(
  teamId: string,
  signal?: AbortSignal,
): Promise<ScheduleSettings> {
  return request<ScheduleSettings>(`/teams/${teamId}/schedule-settings`, signal ? { signal } : {});
}

/** A PUT of the whole: read first, change what was given. */
export function saveScheduleSettings(
  teamId: string,
  body: ScheduleSettings,
): Promise<ScheduleSettings> {
  return request<ScheduleSettings>(`/teams/${teamId}/schedule-settings`, { method: "PUT", body });
}
