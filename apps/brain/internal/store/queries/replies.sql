-- The reply to a channel run, written in the transaction that finishes it. It
-- answers the newest message the run read, whether it came in as the input or
-- as a steer. A message that arrived after the run's last request was steered
-- into it and never read: it goes to the follow-up run, and unread_since, when
-- the first such steer was written, keeps this reply from quoting it. A message
-- and its steer share a transaction, so they share now(). A run that does not
-- answer a channel, or whose session came from none, inserts nothing and the
-- caller gets pgx.ErrNoRows. So does a custom channel with no reply URL: it
-- takes messages in and has nowhere to post back to, and a reply written for
-- it could only be given up. A run a schedule or a watcher started (its
-- root, as for InsertApprovalPrompt; a channel run is its own) read no
-- message, though it shares its chat's conversation: it quotes none.
-- name: InsertReply :one
INSERT INTO replies (team_id, run_id, session_id, channel_id, in_reply_to, kind, text)
SELECT r.team_id, r.id, r.session_id, s.channel_id,
       (SELECT m.id FROM messages m WHERE m.session_id = r.session_id AND NOT m.answer AND NOT run_fired(r.root_run_id)
          AND (sqlc.narg('unread_since')::timestamptz IS NULL OR m.received_at < sqlc.narg('unread_since')::timestamptz)
        ORDER BY m.received_at DESC, m.id DESC LIMIT 1),
       sqlc.arg('kind')::text, sqlc.arg('text')::text
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN channels ch ON ch.id = s.channel_id
WHERE r.id = sqlc.arg('run_id')::uuid AND r.reply_to_channel
  AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL)
RETURNING *;

-- The replies due now, at most one per conversation: the oldest still pending.
-- A conversation is read in order, so a reply waiting to be retried holds back
-- the ones after it, and only those.
--
-- A claim is a committed mark, not a held lock: the sender posts to the
-- provider between claiming and marking, and a transaction held open across
-- that would hold a connection for as long as the provider is slow. The claim
-- pushes next_attempt_at out by the lease, so nobody else takes the reply while
-- it is being sent, and a sender that died with it is retried once the lease
-- runs out. SKIP LOCKED only keeps two senders from claiming one row at once.
--
-- attempts is the claim's own number. The marks below match on it, so a
-- sender whose lease ran out cannot mark a newer attempt.
-- name: ClaimDueReplies :many
WITH claimed AS (
    UPDATE replies r
    SET attempts = r.attempts + 1,
        next_attempt_at = now() + make_interval(secs => sqlc.arg('lease_seconds')::float8)
    WHERE r.id IN (
        SELECT d.id FROM replies d
        WHERE d.status = 'pending' AND d.next_attempt_at <= now()
          -- A deleted team's channels take no messages; its replies wait for
          -- the purge that deletes them rather than going out after it.
          AND EXISTS (SELECT 1 FROM teams t WHERE t.id = d.team_id AND t.deleted_at IS NULL)
          -- A socket's channels are sent by the process holding the socket:
          -- it claims those it holds, and every other sender leaves them.
          AND CASE WHEN sqlc.arg('held_only')::bool
                   THEN d.channel_id = ANY(sqlc.arg('held')::uuid[])
                   ELSE NOT EXISTS (SELECT 1 FROM channels s
                                    WHERE s.id = d.channel_id AND s.provider = ANY(sqlc.arg('sockets')::text[]))
              END
          AND NOT EXISTS (
              SELECT 1 FROM replies o
              WHERE o.session_id = d.session_id AND o.status = 'pending' AND o.id < d.id)
        ORDER BY d.next_attempt_at, d.id
        LIMIT sqlc.arg('batch_size')
        FOR UPDATE SKIP LOCKED)
    RETURNING r.*
)
-- A reply goes out as its run's bot when that is still a bot of the reply's
-- own channel, else as the channel's own, the bot with the channel's id: a
-- run whose bot was deleted is answered by the channel's own, never by
-- another channel's credentials. NULL is a channel with no bot (custom),
-- whose secrets are its own.
SELECT c.id, c.run_id, c.team_id, c.channel_id, c.kind, c.text, c.attempts, c.parts_sent, c.event_seq, c.detail,
       ch.provider, ch.reply_url,
       s.provider_ref AS session_ref, s.kind AS session_kind,
       m.external_id AS in_reply_to,
       sb.id AS bot_id,
       -- Who wrote it, and who handed that run over, for a receiver that
       -- names the agent (custom): its root's, as a delegate speaks under it.
       root.agent_name AS agent_name,
       coalesce((SELECT h.from_agent FROM handovers h WHERE h.run_id = root.id AND h.state = 'started'), '')::text AS handed_over_by
FROM claimed c
JOIN channels ch ON ch.id = c.channel_id
JOIN sessions s ON s.id = c.session_id
JOIN runs r ON r.id = c.run_id
JOIN runs root ON root.id = r.root_run_id
LEFT JOIN bots sb ON sb.id = (
    -- Of this channel's bots, the one named, else the channel's own: the
    -- order puts false (not the channel's own) first. The same pick as
    -- ClaimDueNotices's.
    SELECT b.id FROM bots b
    WHERE b.channel_id = c.channel_id AND (b.id = r.bot_id OR b.id = c.channel_id)
    ORDER BY b.id = c.channel_id
    LIMIT 1)
LEFT JOIN messages m ON m.id = c.in_reply_to
ORDER BY c.id;

-- A part went out. Matched on attempts like every mark, so a sender whose
-- lease ran out cannot move another's progress. The first part says where it
-- landed, for a platform that names it (Slack's "<channel>:<ts>"); a later
-- part keeps what the first said.
-- name: ReplyPartSent :execrows
UPDATE replies SET parts_sent = sqlc.arg('parts_sent'),
                   posted_ref = coalesce(posted_ref, sqlc.narg('posted_ref'))
WHERE id = sqlc.arg('id') AND status = 'pending' AND attempts = sqlc.arg('attempts');

-- A file reply's lease, pushed out to what sending the file may take before
-- it is sent: a large one outlasts the claim's. Matched on attempts, so a
-- lease another sender took since is not extended; no row says so.
-- name: ExtendReplyLease :execrows
UPDATE replies
SET next_attempt_at = now() + make_interval(secs => sqlc.arg('lease_seconds')::float8)
WHERE id = sqlc.arg('id') AND status = 'pending' AND attempts = sqlc.arg('attempts');

-- name: ReplySent :execrows
UPDATE replies SET status = 'sent', sent_at = now(), last_error = NULL
WHERE id = sqlc.arg('id') AND status = 'pending' AND attempts = sqlc.arg('attempts');

-- name: RetryReply :execrows
UPDATE replies
SET last_error = sqlc.arg('error')::text,
    next_attempt_at = now() + make_interval(secs => sqlc.arg('retry_seconds')::float8)
WHERE id = sqlc.arg('id') AND status = 'pending' AND attempts = sqlc.arg('attempts');

-- name: GiveUpReply :execrows
UPDATE replies SET status = 'failed', last_error = sqlc.arg('error')::text
WHERE id = sqlc.arg('id') AND status = 'pending' AND attempts = sqlc.arg('attempts');

-- What became of each of these runs' answers. A run that answers no channel
-- has none and is not in the result; its events are not its answer. Rides
-- replies_one_per_run.
-- name: ListRunReplies :many
SELECT run_id, kind, status, attempts, last_error, sent_at, next_attempt_at
FROM replies
WHERE run_id = ANY(sqlc.arg('run_ids')::uuid[]) AND kind IN ('answer', 'apology');

-- Whether a run's steps are sent to its conversation as they happen: a run
-- that answers a channel whose reply_mode is events. Only a top-level run
-- answers a channel (runs_reply_from_a_root), so a delegated run's steps are
-- its parent's to tell.
-- name: RunShowsEvents :one
SELECT EXISTS (
    SELECT 1 FROM runs r
    JOIN sessions s ON s.id = r.session_id
    JOIN channels ch ON ch.id = s.channel_id
    WHERE r.id = sqlc.arg('run_id')::uuid
      AND r.reply_to_channel
      AND ch.reply_mode = 'events'
      AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL))::bool;

-- One step of a run, sent to its conversation. Only for a run RunShowsEvents
-- holds for, read again here so a channel switched to final since the run
-- began is sent no more. It quotes nothing. Written again for the same run
-- event, as a retried write is, it is still one row.
-- name: InsertEventReply :execrows
INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, event_seq)
SELECT r.team_id, r.id, r.session_id, s.channel_id, 'event', sqlc.arg('text')::text, sqlc.arg('event_seq')::integer
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN channels ch ON ch.id = s.channel_id
WHERE r.id = sqlc.arg('run_id')::uuid
  AND r.reply_to_channel
  AND ch.reply_mode = 'events'
  AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL)
ON CONFLICT (run_id, event_seq) WHERE event_seq IS NOT NULL DO NOTHING;

-- name: RunTriggerWord :one
-- The word a run's bot is called by: empty when it has none, or when the
-- run's channel has no bot, so a run is never failed for asking. The run's
-- own bot, which may have an id of its own; a run from before runs named
-- their bot reads its channel's first, which shares the channel's id.
SELECT COALESCE((
    SELECT b.trigger_word FROM runs r
    JOIN sessions s ON s.id = r.session_id
    JOIN bots b ON b.id = coalesce(r.bot_id, s.channel_id)
    WHERE r.id = sqlc.arg('run_id')::uuid), '')::text;

-- A run that waits for a person asks them in its conversation: what the
-- agent said and the brain's footer, with detail naming the requests for the
-- platform's buttons. Keyed by the waiting event, so a run that asks again
-- later asks again, and a park written twice is one prompt. Only a top-level
-- run answers a channel; one whose session came from none, or a custom
-- channel with no reply URL (nowhere to post), inserts nothing.
-- It answers the newest message the run read, as its answer will; a fired
-- run's root read none (InsertReply).
-- name: InsertApprovalPrompt :execrows
INSERT INTO replies (team_id, run_id, session_id, channel_id, in_reply_to, kind, text, event_seq, detail)
SELECT r.team_id, r.id, r.session_id, s.channel_id,
       (SELECT m.id FROM messages m WHERE m.session_id = r.session_id AND NOT run_fired(r.root_run_id)
        ORDER BY m.received_at DESC, m.id DESC LIMIT 1),
       'approval', sqlc.arg('text')::text, sqlc.arg('event_seq')::integer, sqlc.arg('detail')::jsonb
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN channels ch ON ch.id = s.channel_id
WHERE r.id = sqlc.arg('run_id')::uuid AND r.reply_to_channel
  AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL)
ON CONFLICT (run_id, event_seq) WHERE event_seq IS NOT NULL DO NOTHING;

-- The brain's short word on an answer given in the chat, on the run that
-- asked, answering the message (or the tap) it is about: one at most for
-- each, so a delivery the platform repeats is told once. A custom channel
-- with no reply URL is told nothing, as InsertReply: it has nowhere to post.
-- Nor is a chat read on its stream, which shows the answer itself.
-- name: InsertNotice :execrows
INSERT INTO replies (team_id, run_id, session_id, channel_id, in_reply_to, kind, text, detail)
SELECT sqlc.arg('team_id')::uuid, sqlc.arg('run_id')::uuid, sqlc.arg('session_id')::uuid,
       ch.id, sqlc.arg('message_id')::uuid, 'notice', sqlc.arg('text')::text,
       sqlc.narg('detail')::jsonb
FROM channels ch
WHERE ch.id = sqlc.arg('channel_id')::uuid
  AND NOT read_live(ch.provider)
  AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL)
ON CONFLICT (in_reply_to) WHERE kind = 'notice' DO NOTHING;

-- A file a run hands its person (send_file): written for a run that answers a
-- channel which can be posted back to, as InsertReply is, and only for a file
-- of the run's own session, so another conversation's id inserts nothing. It
-- quotes nothing, as a step does. text is the file's name and detail its
-- caption. A call made again is still one reply.
-- name: InsertFileReply :execrows
INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, detail, attachment_id, call_id)
SELECT r.team_id, r.id, r.session_id, s.channel_id, 'file', a.filename,
       sqlc.narg('detail')::jsonb, a.id, sqlc.arg('call_id')::text
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN channels ch ON ch.id = s.channel_id
JOIN attachments a ON a.id = sqlc.arg('attachment_id')::uuid AND a.session_id = r.session_id
WHERE r.id = sqlc.arg('run_id')::uuid
  AND r.reply_to_channel
  AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL)
ON CONFLICT (run_id, call_id) WHERE kind = 'file' DO NOTHING;

-- Whether a call's file reply was written: what InsertFileReply writing
-- none means, a call made again, or a channel that can no longer be posted
-- to. Rides replies_one_per_file_call.
-- name: FileReplyExists :one
SELECT EXISTS (
    SELECT 1 FROM replies
    WHERE run_id = sqlc.arg('run_id')::uuid AND call_id = sqlc.arg('call_id')::text AND kind = 'file')::bool;

-- What became of a call's file reply so far: pending while it is being sent
-- or waits for a retry, then sent or failed. send_file reads it to tell the
-- model what happened rather than that the file was queued. Rides
-- replies_one_per_file_call.
-- name: GetFileReplyStatus :one
SELECT status, last_error FROM replies
WHERE run_id = sqlc.arg('run_id')::uuid AND call_id = sqlc.arg('call_id')::text AND kind = 'file';

-- How many files a run has sent, each call once whether its reply or its
-- event was written: a run resumed holds to the ten it may send, counting
-- those before.
-- name: CountRunFilesSent :one
SELECT count(*) FROM (
    SELECT call_id FROM replies WHERE run_id = sqlc.arg('run_id')::uuid AND kind = 'file'
      -- A chart's picture is show's, not a file the run handed over.
      AND NOT coalesce((detail->>'picture')::bool, false)
    UNION
    SELECT payload->>'tool_call_id' FROM run_events WHERE run_id = sqlc.arg('run_id')::uuid AND kind = 'file_sent'
) AS sent;

-- Where a conversation's files can reach. One read on its stream, the
-- dashboard's, the app's or the API's, takes them there: it has no channel,
-- or one nothing posts to (read_live). Any other is its
-- channel's provider, and whether that channel can be posted back to.
-- name: GetSessionFileReach :one
SELECT (s.channel_id IS NULL OR read_live(ch.provider))::bool AS streamed,
       COALESCE(ch.provider, '')::text AS provider,
       (ch.provider IS NOT NULL AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL))::bool AS postable
FROM sessions s
LEFT JOIN channels ch ON ch.id = s.channel_id
WHERE s.id = sqlc.arg('session_id')::uuid;

-- The file a reply sends, read by the sender just before it posts it.
-- name: GetReplyFile :one
SELECT a.team_id, a.object_key, a.filename, a.media_type, a.size_bytes
FROM replies r
JOIN attachments a ON a.id = r.attachment_id AND a.session_id = r.session_id
WHERE r.id = sqlc.arg('id');

-- What a top-level run said as it parked, when nobody is asked anything: it
-- waits for sandbox room or an answer, or its approvals were all given before
-- it parked and it is queued again at once. Sent as a step is but whatever
-- the channel's reply mode: without it the person hears nothing until the run
-- carries on, or never hears those words. Named by its waiting event, so a
-- park retried is sent once.
-- name: InsertWaitingReply :execrows
INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, event_seq)
SELECT r.team_id, r.id, r.session_id, s.channel_id, 'event', sqlc.arg('text')::text, sqlc.arg('event_seq')::integer
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN channels ch ON ch.id = s.channel_id
WHERE r.id = sqlc.arg('run_id')::uuid
  AND r.reply_to_channel
  AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL)
ON CONFLICT (run_id, event_seq) WHERE event_seq IS NOT NULL DO NOTHING;

-- Whether a run can tell its person something while it works (reply), and
-- how: its tree answers a person's message, on a stream (the dashboard's, the
-- app's or the API's), or on a channel it can post to. A schedule's or a watcher's run
-- answers nobody who is waiting, in its own conversation or in the chat it
-- shares, so it says no; a delegate answers as its root does. streamed is a conversation read on its stream,
-- whose event is the delivery. asks is whether it can ask its person
-- something and wait (ask): the same, a schedule's or a watcher's
-- included, whose owner is asked in the chat it posts to; but not one in
-- its own conversation on the dashboard (triggers names it
-- 'trigger:<id>'), where nobody writes and no chat of theirs is, so
-- nothing could answer it.
-- no_channel is a conversation the API or the CLI began: read on its stream,
-- with no chat to tap a choice in.
-- name: GetReplyReach :one
SELECT (s.schedule_id IS NULL AND s.watcher_id IS NULL AND NOT run_fired(root.id)
        AND (s.channel_id IS NULL OR read_live(ch.provider)
             OR (root.reply_to_channel AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL))))::bool AS answers,
       (s.channel_id IS NULL OR read_live(ch.provider))::bool AS streamed,
       (s.channel_id IS NULL)::bool AS no_channel,
       ((s.channel_id IS NULL OR read_live(ch.provider)
         OR (root.reply_to_channel AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL)))
        AND s.provider_ref IS DISTINCT FROM 'trigger:' || coalesce(s.schedule_id, s.watcher_id)::text)::bool AS asks
FROM runs r
JOIN runs root ON root.id = r.root_run_id
JOIN sessions s ON s.id = root.session_id
LEFT JOIN channels ch ON ch.id = s.channel_id
WHERE r.id = sqlc.arg('run_id')::uuid;

-- What a run, or a delegate of it, told its person, sent to the root's
-- channel as a step is, whatever its reply mode: the person is waiting on it,
-- as on a waiting line. Named by its said event, so a write retried is one
-- reply. Read again here, so a conversation that can no longer be posted to
-- is sent nothing. detail is what show drew ({surface, ...}), for a
-- provider that draws it; null for words.
-- name: InsertSaidReply :execrows
INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, event_seq, detail)
SELECT r.team_id, r.id, root.session_id, s.channel_id, 'event', sqlc.arg('text')::text, sqlc.arg('event_seq')::integer,
       sqlc.narg('detail')::jsonb
FROM runs r
JOIN runs root ON root.id = r.root_run_id
JOIN sessions s ON s.id = root.session_id
JOIN channels ch ON ch.id = s.channel_id
WHERE r.id = sqlc.arg('run_id')::uuid
  AND root.reply_to_channel
  AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL)
ON CONFLICT (run_id, event_seq) WHERE event_seq IS NOT NULL DO NOTHING;

-- The side answers a run has given, in any of its executions: its said
-- events named by aside's call. Keep 'aside:%' in step with aside.go's
-- asidePrefix.
-- name: CountRunAsides :one
SELECT count(*) FROM run_events
WHERE run_id = sqlc.arg('run_id')::uuid AND kind = 'said' AND payload->>'tool_call_id' LIKE 'aside:%';

-- How often a run's tree has told its person something unasked, for
-- reply's limit: every delegate's counts, so a tree of five cannot send
-- fifty. What it showed (show) is told too, so words and surfaces share the
-- one limit. Each message the tree read while it worked, beyond the one that
-- started it, gives the tree one more say: room for its answer, however
-- much it said before; a yes or no to a request is a decision and nothing the
-- tree read. A message with no row (a direct session steered
-- through the API) gives none, and the count never falls below zero.
-- name: CountSaidInTree :one
SELECT greatest(0,
    (SELECT count(*) FROM run_events e
     JOIN runs r ON r.id = e.run_id
     WHERE r.root_run_id = sqlc.arg('root_id')::uuid AND e.kind IN ('said', 'ui'))
  - (SELECT count(*) FROM runs root
     JOIN messages m ON m.session_id = root.session_id AND m.received_at >= root.created_at
     WHERE root.id = sqlc.arg('root_id')::uuid AND m.id IS DISTINCT FROM root.message_id AND NOT m.answer
       -- legacy-asks: messages.consumed_by, for a message from before.
       AND (m.consumed_by IN (SELECT r.id FROM runs r WHERE r.root_run_id = root.id)
         OR EXISTS (SELECT 1 FROM message_asks a JOIN runs r ON r.id = a.consumed_by
                    WHERE a.message_id = m.id AND r.root_run_id = root.id)))
)::bigint AS said;

-- What a delegate told its person, oldest first, for the report its parent
-- reads: so the parent does not say it again. Only what reached them: on a
-- channel, a said event with its reply queued; on a conversation read on its
-- stream (GetReplyReach's streamed), where the event is the delivery, every
-- one. One whose post failed was put in the
-- delegate's answer instead, so the parent passes it on. What it showed
-- (show) on a channel is the text its reply carries, without the agent's
-- name the post puts before it; on a stream, which posts no reply, it is the
-- surface itself (spec), which the caller puts into words.
-- name: ListRunSaid :many
SELECT coalesce(CASE
          WHEN e.kind = 'ui' AND r.parent_run_id IS NOT NULL
               AND left(rp.text, length(r.agent_name) + 2) = r.agent_name || ': '
            THEN substr(rp.text, length(r.agent_name) + 3)
          WHEN e.kind = 'ui' THEN rp.text
          ELSE e.payload->>'text'
        END, '')::text AS text,
       (CASE WHEN e.kind = 'ui' AND rp.id IS NULL THEN e.payload->'spec' END)::jsonb AS spec
FROM run_events e
JOIN runs r ON r.id = e.run_id
JOIN runs root ON root.id = r.root_run_id
JOIN sessions s ON s.id = root.session_id
LEFT JOIN channels ch ON ch.id = s.channel_id
LEFT JOIN replies rp ON rp.run_id = e.run_id AND rp.event_seq = e.seq
WHERE e.run_id = sqlc.arg('run_id')::uuid AND e.kind IN ('said', 'ui')
  AND (rp.id IS NOT NULL OR s.channel_id IS NULL OR read_live(ch.provider))
ORDER BY e.seq;

-- The surface a run showed in a conversation, named as its reply is
-- (<run id>:<seq>), for a tap on it: only in the conversation it was shown
-- in, so a tap cannot name another's.
-- name: GetShownReply :one
SELECT run_id, text, detail FROM replies
WHERE run_id = sqlc.arg('run_id')::uuid AND event_seq = sqlc.arg('event_seq')::integer
  AND session_id = sqlc.arg('session_id')::uuid AND detail ? 'surface';

-- The surface a run showed in a conversation read on its stream, the
-- dashboard's, which posts no reply: the run's ui event, as GetShownReply
-- finds a channel's by the reply that posted it, in the same session only.
-- name: GetShownEvent :one
SELECT (e.payload->'spec')::jsonb AS spec
FROM run_events e JOIN runs r ON r.id = e.run_id
WHERE e.run_id = sqlc.arg('run_id')::uuid AND e.seq = sqlc.arg('seq')::integer
  AND e.kind = 'ui' AND r.session_id = sqlc.arg('session_id')::uuid;

-- The prompt a tapped message showed, as it was stored: what a platform
-- redraws once the request is answered, rather than the words it hands back.
-- Found by where it was posted, in the tapped channel, so a request a later
-- prompt lists again is redrawn as the message tapped showed it.
-- name: GetApprovalPrompt :one
SELECT text, detail FROM replies
WHERE channel_id = sqlc.arg('channel_id')::uuid AND posted_ref = sqlc.arg('posted_ref')::text
  AND run_id = sqlc.arg('run_id')::uuid AND kind = 'approval'
  AND detail->'requests' @> jsonb_build_array(jsonb_build_object('id', sqlc.arg('approval_id')::text))
ORDER BY id DESC
LIMIT 1;

-- A status row is a step or what a run said, a reply of kind event whose
-- detail holds no surface: it is drawn into its run's status message, posted
-- once and edited. These read it for the sender.
--
-- The status message a status row is drawn into: the one the reply before it
-- in the conversation was, when that reply is a status row of the same tree,
-- was sent, and nobody has written since. Anything else posted or written
-- after it starts a new one, so the status is only ever edited while it is
-- the newest message. first_id is its first row, where its lines begin, and
-- open_ms how long ago that row was sent, when the message was posted, for a
-- platform that lets a message be edited only for a while: an age, measured
-- on the clock that stamped it, so no other clock's skew reaches it.
-- name: OpenStatus :one
WITH me AS (
    SELECT r.id, r.session_id, r.channel_id, ru.root_run_id
    FROM replies r JOIN runs ru ON ru.id = r.run_id
    WHERE r.id = sqlc.arg('id')
), before AS (
    SELECT p.id, p.run_id, p.kind, p.detail, p.status, p.posted_ref, p.sent_at
    FROM replies p JOIN me ON p.session_id = me.session_id
    -- A reply given up reached nobody, unless a part of it went out first.
    WHERE p.id < me.id AND (p.status <> 'failed' OR p.parts_sent > 0)
    ORDER BY p.id DESC
    LIMIT 1
)
SELECT b.posted_ref::text AS ref, f.id::bigint AS first_id,
       greatest(0, extract(epoch FROM now() - coalesce(f.sent_at, b.sent_at)) * 1000)::bigint AS open_ms
FROM before b
JOIN me ON true
CROSS JOIN LATERAL (SELECT f.id, f.sent_at FROM replies f
                    WHERE f.channel_id = me.channel_id AND f.posted_ref = b.posted_ref
                    ORDER BY f.id LIMIT 1) f
JOIN runs br ON br.id = b.run_id
WHERE br.root_run_id = me.root_run_id
  AND b.kind = 'event' AND NOT coalesce(b.detail ? 'surface', false)
  AND b.status = 'sent' AND b.posted_ref IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM messages m
                  WHERE m.session_id = me.session_id AND m.received_at > b.sent_at);

-- The lines of a status message: the session's replies from from_id up to
-- the newest already queued, oldest first, stopping at the first reply after
-- this one that is not a status row of the same tree (none after it is given
-- up yet: a conversation's replies are sent in order). Between from_id, where
-- OpenStatus found the message begins, and this row lie only the tree's
-- status rows, and replies given up before any part went out, which
-- OpenStatus passes over: anything else would have closed the message. Those
-- reached nobody and are no lines, but for the tree's own status rows: one
-- given up is still a line of its status, drawn by this edit as by any.
-- step is whether the row is a tool call's line rather than words the run
-- said.
-- name: StatusLines :many
WITH me AS (
    SELECT r.id, r.session_id, ru.root_run_id
    FROM replies r JOIN runs ru ON ru.id = r.run_id
    WHERE r.id = sqlc.arg('id')
), stop AS (
    SELECT min(o.id) AS id
    FROM replies o
    JOIN me ON o.session_id = me.session_id
    JOIN runs orun ON orun.id = o.run_id
    WHERE o.id > me.id
      AND NOT (orun.root_run_id = me.root_run_id AND o.kind = 'event' AND NOT coalesce(o.detail ? 'surface', false))
)
SELECT r.id, r.text, r.detail, r.status, coalesce(e.kind = 'tool_call', false)::bool AS step
FROM replies r
JOIN me ON r.session_id = me.session_id
JOIN runs ru ON ru.id = r.run_id
LEFT JOIN run_events e ON e.run_id = r.run_id AND e.seq = r.event_seq
CROSS JOIN stop
WHERE r.id >= sqlc.arg('from_id')
  AND (r.status <> 'failed'
       OR (ru.root_run_id = me.root_run_id AND r.kind = 'event' AND NOT coalesce(r.detail ? 'surface', false)))
  AND (stop.id IS NULL OR r.id < stop.id)
ORDER BY r.id;

-- Status rows drawn by another's send, which carried their lines: sent, as
-- that message, where its platform said where it landed.
-- name: StatusSent :execrows
UPDATE replies SET status = 'sent', sent_at = now(), last_error = NULL, posted_ref = sqlc.narg('posted_ref')
WHERE id = ANY(sqlc.arg('ids')::bigint[]) AND status = 'pending';

-- A run a person's message started, still waiting for a free slot, says so
-- in its conversation, once: in reply to that message, in the session's order
-- like every reply. Written only while the run is queued, so a run that
-- started meanwhile says nothing; only for a run that answers a channel which
-- can be posted back to, as InsertReply. A second write does nothing.
-- QueuePlace (runs.sql) holds the same rule, so a check is queued only where
-- this could write: change the two together.
-- name: InsertQueuedReply :execrows
INSERT INTO replies (team_id, run_id, session_id, channel_id, in_reply_to, kind, text)
SELECT r.team_id, r.id, r.session_id, s.channel_id, r.message_id, 'queued', sqlc.arg('text')::text
FROM runs r
JOIN sessions s ON s.id = r.session_id
JOIN channels ch ON ch.id = s.channel_id
WHERE r.id = sqlc.arg('run_id')::uuid AND r.status = 'queued' AND r.reply_to_channel
  AND r.message_id IS NOT NULL
  AND (ch.provider <> 'custom' OR ch.reply_url IS NOT NULL)
ON CONFLICT (run_id) WHERE kind = 'queued' DO NOTHING;
