-- The app's channel: the devices its people linked. See internal/api/device
-- and internal/api/channels/devices.go.

-- A device waiting to be claimed, made when its person presses Link. Any
-- other of theirs still waiting on the channel goes: a second press makes a
-- new pass, and the first is dead. No row: the channel is no app channel of
-- the team, or was deleted.
-- name: CreateDevice :one
WITH earlier AS (
    DELETE FROM devices
    WHERE channel_id = sqlc.arg('channel_id')::uuid AND user_id = sqlc.arg('user_id')::uuid AND pass_hash IS NOT NULL
)
INSERT INTO devices (team_id, channel_id, user_id, name, platform, pass_hash, challenge, pass_expires_at)
SELECT c.team_id, c.id, sqlc.arg('user_id')::uuid, sqlc.arg('name')::text, sqlc.arg('platform')::text,
       sqlc.arg('pass_hash')::bytea, sqlc.arg('challenge')::bytea,
       now() + make_interval(secs => sqlc.arg('pass_seconds')::float8)
FROM channels c
WHERE c.id = sqlc.arg('channel_id')::uuid AND c.team_id = sqlc.arg('team_id')::uuid AND c.provider = 'device'
RETURNING *;

-- How many devices a person has linked on a channel.
-- name: CountLinkedDevices :one
SELECT count(*) FROM devices
WHERE channel_id = sqlc.arg('channel_id')::uuid AND user_id = sqlc.arg('user_id')::uuid AND key_hash IS NOT NULL;

-- The pass taken, once: the device it names becomes a linked one, whose key
-- is the hash given. No row: no such pass, one taken already or out of date,
-- a challenge the caller's secret is not behind, or a person who is no
-- longer in the team. The membership is held until this commits: a removal
-- meanwhile waits, and then finds the device linked and signs it out
-- (RemoveMember), or went first and leaves nothing to claim it with.
-- name: ClaimDevice :one
WITH member AS (
    SELECT m.team_id, m.user_id FROM team_members m
    JOIN devices w ON w.team_id = m.team_id AND w.user_id = m.user_id
    WHERE w.pass_hash = sqlc.arg('pass_hash')::bytea
    FOR KEY SHARE OF m
)
UPDATE devices d
SET key_hash = sqlc.arg('key_hash')::bytea, app_version = sqlc.arg('app_version')::text,
    linked_at = now(), last_seen_at = now(), pass_hash = NULL, challenge = NULL, pass_expires_at = NULL
FROM member m, teams t
WHERE d.pass_hash = sqlc.arg('pass_hash')::bytea AND d.challenge = sqlc.arg('challenge')::bytea
  AND d.pass_expires_at > now()
  AND m.team_id = d.team_id AND m.user_id = d.user_id
  AND t.id = d.team_id AND t.deleted_at IS NULL
RETURNING d.id, d.name, t.name AS team_name;

-- Who a key speaks for: its device, whose person is in the team, and whose
-- team is not deleted. Asked on every call and before every read of a
-- stream, so a device signed out stops at the next. stale is whether it was
-- last marked as seen a minute ago or more (SeeDevice).
-- name: DeviceByKey :one
SELECT sqlc.embed(d), t.name AS team_name, u.email, u.subject,
       coalesce(account_name(u.name, u.issuer, u.subject), '')::text AS person_name,
       (d.last_seen_at < now() - interval '1 minute')::bool AS stale
FROM devices d
JOIN users u ON u.id = d.user_id
JOIN teams t ON t.id = d.team_id AND t.deleted_at IS NULL
JOIN team_members m ON m.team_id = d.team_id AND m.user_id = d.user_id
WHERE d.key_hash = sqlc.arg('key_hash')::bytea;

-- A device signed out, by the key it had: when, and who did it, by name;
-- empty when its person left the team, or that user is gone.
-- name: SignedOutDevice :one
SELECT d.signed_out_at::timestamptz AS signed_out_at,
       COALESCE(NULLIF(u.name, ''), NULLIF(u.email, ''), u.subject, '')::text AS signed_out_by
FROM devices d LEFT JOIN users u ON u.id = d.signed_out_by
WHERE d.spent_key_hash = sqlc.arg('key_hash')::bytea;

-- name: SeeDevice :exec
UPDATE devices SET last_seen_at = now() WHERE id = $1 AND key_hash IS NOT NULL;

-- A channel's devices, linked or signed out, the newest first: one person's
-- (owner), or everyone's. One waiting to be claimed is no device yet. q is in
-- its name, or its owner's name or email.
-- name: ListDevices :many
SELECT sqlc.embed(d), COALESCE(NULLIF(u.name, ''), NULLIF(u.email, ''), u.subject)::text AS owner_name,
       u.email AS owner_email,
       COALESCE(NULLIF(b.name, ''), NULLIF(b.email, ''), b.subject, '')::text AS signed_out_by
FROM devices d
JOIN users u ON u.id = d.user_id
LEFT JOIN users b ON b.id = d.signed_out_by
WHERE d.channel_id = sqlc.arg('channel_id')::uuid AND d.team_id = sqlc.arg('team_id')::uuid
  AND d.linked_at IS NOT NULL
  AND (sqlc.narg('owner')::uuid IS NULL OR d.user_id = sqlc.narg('owner')::uuid)
  AND (cardinality(sqlc.arg('statuses')::text[]) = 0
       OR CASE WHEN d.key_hash IS NULL THEN 'signed_out' ELSE 'linked' END = ANY (sqlc.arg('statuses')::text[]))
  AND (strpos(lower(d.name), lower(sqlc.arg('q')::text)) > 0
       OR strpos(lower(COALESCE(u.name, '')), lower(sqlc.arg('q')::text)) > 0
       OR strpos(lower(COALESCE(u.email, '')), lower(sqlc.arg('q')::text)) > 0)
  AND (NOT sqlc.arg('use_cursor')::bool
       OR (d.linked_at, d.id) < (sqlc.arg('after_linked_at')::timestamptz, sqlc.arg('after_id')::uuid))
ORDER BY d.linked_at DESC, d.id DESC
LIMIT sqlc.arg('page_size');

-- The key made no one's, and kept only to say so. No row: no such device
-- here, not the caller's to sign out, or signed out already.
-- name: MarkDeviceSignedOut :one
UPDATE devices
SET spent_key_hash = key_hash, key_hash = NULL, signed_out_at = now(), signed_out_by = sqlc.arg('by')::uuid
WHERE id = sqlc.arg('id')::uuid AND channel_id = sqlc.arg('channel_id')::uuid AND team_id = sqlc.arg('team_id')::uuid
  AND key_hash IS NOT NULL
  AND (sqlc.arg('any_owner')::bool OR user_id = sqlc.arg('by')::uuid)
RETURNING *;

-- A person who leaves a team: their devices there are signed out for good,
-- so a key from before never works again should they be let back in, and one
-- still waiting to be claimed goes. By nobody: they left.
-- name: SignOutMemberDevices :many
WITH waiting AS (
    DELETE FROM devices
    WHERE team_id = sqlc.arg('team_id')::uuid AND user_id = sqlc.arg('user_id')::uuid AND pass_hash IS NOT NULL
)
UPDATE devices SET spent_key_hash = key_hash, key_hash = NULL, signed_out_at = now()
WHERE team_id = sqlc.arg('team_id')::uuid AND user_id = sqlc.arg('user_id')::uuid AND key_hash IS NOT NULL
RETURNING id;

-- What goes on with words said on a signed-out device: each top-level run at
-- work in its person's chat that carries on work of one that took some
-- (came_of), or will read some itself, and is not asked to stop yet; and, in
-- its place, the chain it is in. A chain with only a hand-over on its way is
-- one too. The chat is one person's own, so what stops is theirs. by and who
-- are who signed the device out, for a chain's own line. None for a device
-- still linked.
-- name: ListSignedOutDeviceWork :many
WITH lost AS (
    SELECT d.id AS device, d.signed_out_by, s.id AS chat
    FROM devices d JOIN sessions s ON s.channel_id = d.channel_id AND s.user_id = d.user_id
    WHERE d.id = sqlc.arg('device_id')::uuid AND d.signed_out_at IS NOT NULL
), work AS (
    SELECT lost.device, lost.signed_out_by, r.id, r.chain_id, r.transcript
    FROM lost JOIN runs r ON r.session_id = lost.chat AND r.parent_run_id IS NULL
                         AND r.status IN ('queued', 'running', 'waiting') AND r.cancel_requested_at IS NULL
    UNION ALL
    SELECT lost.device, lost.signed_out_by, f.root_run_id, h.chain_id, NULL
    FROM lost JOIN handovers h ON h.session_id = lost.chat AND h.state = 'pending' JOIN runs f ON f.id = h.from_run_id
)
SELECT DISTINCT coalesce(work.chain_id, work.id)::uuid AS id, (work.chain_id IS NOT NULL)::bool AS is_chain,
       work.signed_out_by AS by, coalesce(account_name(u.name, u.issuer, u.subject), '')::text AS who
FROM work LEFT JOIN users u ON u.id = work.signed_out_by
WHERE EXISTS (SELECT 1 FROM came_of(work.id) AS came(id)
              JOIN runs t ON t.root_run_id = came.id
              JOIN message_asks a ON a.consumed_by = t.id
              JOIN messages m ON m.id = a.message_id AND m.device_id = work.device)
   OR EXISTS (SELECT 1 FROM message_asks a JOIN messages m ON m.id = a.message_id AND m.device_id = work.device
              WHERE a.transcript = work.transcript AND a.consumed_by IS NULL)
   -- One that a schedule began there took no words.
   OR EXISTS (SELECT 1 FROM came_of(work.id) AS came(id) JOIN runs t ON t.root_run_id = came.id AND t.device_id = work.device);

-- Whether a run carries on work of one that took words said on a device that
-- was signed out since, or that began there without any: what was begun there
-- hands nothing on. Asked before
-- every hand-over, of any channel, so each device is looked up by its id.
-- name: FromSignedOutDevice :one
SELECT EXISTS (
    SELECT 1 FROM runs f
    CROSS JOIN LATERAL came_of(f.root_run_id) AS came(id)
    JOIN runs t ON t.root_run_id = came.id
    LEFT JOIN message_asks a ON a.consumed_by = t.id
    LEFT JOIN messages m ON m.id = a.message_id
    WHERE f.id = sqlc.arg('run_id')::uuid
      AND ((SELECT d.signed_out_at IS NOT NULL FROM devices d WHERE d.id = m.device_id)
        OR (SELECT d.signed_out_at IS NOT NULL FROM devices d WHERE d.id = t.device_id))
)::bool AS signed_out;

-- The chat a person has on an app channel: one, on all their devices. No
-- row: nothing was said in it yet. event_seq is the last of its events.
-- name: DeviceChat :one
SELECT id, event_seq FROM sessions
WHERE channel_id = sqlc.arg('channel_id')::uuid AND user_id = sqlc.arg('user_id')::uuid
  AND kind = 'direct' AND status = 'open' AND schedule_id IS NULL AND watcher_id IS NULL
ORDER BY started_at, id
LIMIT 1;

-- Whom a person is talking with in their chat on an app channel: the agent
-- they last said something to, or that last asked them something or finished,
-- if that was in the last five minutes; else the one whose question waits for
-- them. What they say then that calls nobody goes on with it. No row: nobody.
-- After that a request for their yes is no question: it has a yes and a no of
-- its own, and words about something else would cancel it. Only the newest of
-- the chat's messages and runs are looked at, and those that wait.
-- name: DeviceTalksWith :one
WITH said AS (
    SELECT id, channel_id, received_at, user_id FROM messages
    WHERE session_id = sqlc.arg('session_id')::uuid
    ORDER BY received_at DESC
    LIMIT 20
), ran AS (
    -- A run that ended keeps what it last waited for.
    (SELECT id, agent_id, finished_at, status = 'waiting' AND waiting_for = 'question' AS asks FROM runs
     WHERE session_id = sqlc.arg('session_id')::uuid AND parent_run_id IS NULL AND agent_id IS NOT NULL
     ORDER BY created_at DESC
     LIMIT 20)
    UNION
    SELECT id, agent_id, finished_at, true FROM runs
    WHERE session_id = sqlc.arg('session_id')::uuid AND parent_run_id IS NULL AND agent_id IS NOT NULL
      AND status = 'waiting' AND waiting_for = 'question'
), spoke AS (
    SELECT b.agent_id, said.received_at AS at, false AS asks
    FROM said
    JOIN message_asks k ON k.message_id = said.id
    JOIN bots b ON b.channel_id = said.channel_id
               AND k.transcript = agent_transcript(sqlc.arg('session_id')::uuid, b.agent_id, false, false, said.user_id)
    UNION ALL
    SELECT ran.agent_id, greatest(ran.finished_at,
        (SELECT max(q.created_at) FROM questions q WHERE q.root_run_id = ran.id),
        (SELECT max(a.created_at) FROM approvals a WHERE a.root_run_id = ran.id)),
        ran.asks
    FROM ran
)
SELECT agent_id::uuid FROM spoke
WHERE at > now() - interval '5 minutes' OR asks
ORDER BY at > now() - interval '5 minutes' DESC, at DESC, agent_id
LIMIT 1;

-- The agent a message of an app channel asked: the same words sent again under
-- their key go to whoever had them, whoever the person talks with by now. No
-- row: it asked nobody.
-- name: DeviceMessageAsked :one
SELECT b.agent_id::uuid FROM messages m
JOIN bots b ON b.channel_id = m.channel_id AND b.agent_id IS NOT NULL
JOIN message_asks k ON k.message_id = m.id AND k.transcript = agent_transcript(m.session_id, b.agent_id, false, false, m.user_id)
WHERE m.id = sqlc.arg('message_id')::uuid
ORDER BY b.id
LIMIT 1;

-- The runs a stream of a chat joins in the middle: each that began by event
-- after and was not over by then, a delegate's too. Nothing that follows says
-- whose they are, as what a run begins with does.
-- name: ListRunsUnderWay :many
SELECT r.id, r.agent_name, r.parent_run_id FROM runs r
WHERE r.id IN (
    SELECT w.id FROM runs w
    WHERE w.session_id = sqlc.arg('session_id')::uuid AND w.status IN ('queued', 'running', 'waiting')
    UNION
    SELECT e.run_id FROM run_events e
    WHERE e.session_id = sqlc.arg('session_id')::uuid AND e.session_seq > sqlc.arg('after')::bigint AND e.kind = 'finished'
) AND EXISTS (SELECT 1 FROM run_events b WHERE b.run_id = r.id AND b.kind = 'started' AND b.session_seq <= sqlc.arg('after')::bigint)
ORDER BY r.created_at, r.id;

-- A top-level run in a person's own chat on an app channel.
-- name: DeviceRun :one
SELECT r.id FROM runs r
JOIN sessions s ON s.id = r.session_id
WHERE r.id = sqlc.arg('run_id')::uuid AND r.parent_run_id IS NULL
  AND s.channel_id = sqlc.arg('channel_id')::uuid AND s.user_id = sqlc.arg('user_id')::uuid;

-- A request made in a person's own chat on an app channel, whoever it asks.
-- name: DeviceApproval :one
SELECT sqlc.embed(a), s.id AS session_id, s.event_seq
FROM approvals a
JOIN runs r ON r.id = a.root_run_id
JOIN sessions s ON s.id = r.session_id
WHERE a.id = sqlc.arg('id')::uuid
  AND s.channel_id = sqlc.arg('channel_id')::uuid AND s.user_id = sqlc.arg('user_id')::uuid;

-- Whether an answer is still being written: by whoever a message asks (who
-- has not taken it, or is at work on it), or by a run. A run is at work until
-- it is over or stops for a person, who then has the word; one that waits for
-- room, or for its own delegates, goes on by itself, unless nothing in its tree
-- goes on before the person says so. That is judged run by run, as one may work
-- while another beside it waits: each run not over waits for a delegate of its
-- own, or for a yes the person was asked for (approval_prompted), with no answer
-- it has yet to act on; and none is done with a report its root has yet to read.
-- A call a run makes beside the one that waits is not looked at: where it ends
-- later, what came of it is told with what follows the yes. A delegate that
-- took the message, or that asked for a yes under its own run as one in the
-- background does, is its root's work. One that handed its work on is answered
-- by whoever has it now, so every run of the chat that carries it on counts
-- (came_of), and a hand-over on its way. Asked before each read of a stream,
-- so the runs are found by their chat, never by a scan.
-- name: StillAnswering :one
WITH took AS (
    SELECT r.id, r.session_id FROM runs r
    WHERE r.id = ANY (ARRAY(SELECT t.root_run_id FROM message_asks k
                            JOIN runs t ON t.id = k.consumed_by
                            WHERE k.message_id = sqlc.narg('message_id')::uuid)
                      || (SELECT t.root_run_id FROM runs t WHERE t.id = sqlc.narg('run_id')::uuid))
), working AS (
    SELECT r.id FROM runs r
    WHERE r.session_id IN (SELECT session_id FROM took) AND r.parent_run_id IS NULL
      AND r.status IN ('queued', 'running', 'waiting')
      AND NOT (r.status = 'waiting' AND r.waiting_for IN ('approval', 'question'))
      AND NOT (r.status = 'waiting' AND r.waiting_for = 'delegates' AND (
          SELECT bool_and(d.finished_at IS NULL
              AND (EXISTS (SELECT 1 FROM approvals a WHERE a.run_id = d.id AND a.status = 'pending')
                OR EXISTS (SELECT 1 FROM runs c WHERE c.parent_run_id = d.id AND c.finished_at IS NULL))
              AND NOT EXISTS (
                  SELECT 1 FROM approvals a WHERE a.run_id = d.id AND a.told_at IS NULL AND a.status <> 'cancelled'
                    AND NOT (a.status = 'pending' AND a.expires_at > now() AND EXISTS (
                        SELECT 1 FROM run_events e WHERE e.run_id = r.id AND e.kind = 'approval_prompted'
                          AND e.payload ->> 'approval_id' = a.id::text))))
          FROM runs d WHERE d.root_run_id = r.id
            AND (d.finished_at IS NULL OR (d.background AND d.told_at IS NULL))))
    UNION
    SELECT f.root_run_id FROM handovers h JOIN runs f ON f.id = h.from_run_id
    WHERE h.session_id IN (SELECT session_id FROM took) AND h.state = 'pending'
)
SELECT (EXISTS (SELECT 1 FROM message_asks k
                WHERE k.message_id = sqlc.narg('message_id')::uuid AND k.consumed_by IS NULL)
     OR EXISTS (SELECT 1 FROM working CROSS JOIN LATERAL came_of(working.id) AS came(id)
                JOIN took ON took.id = came.id))::bool;

-- The app channels of the teams a person is in, and whether their role lets
-- them talk there, which is what linking a device is for.
-- name: ListDeviceChannels :many
SELECT c.id, c.name, t.id AS team_id, t.name AS team_name,
       EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role = m.role AND rp.action = 'run:write')::bool AS may_link
FROM team_members m
JOIN teams t ON t.id = m.team_id AND t.deleted_at IS NULL
JOIN channels c ON c.team_id = t.id AND c.provider = 'device'
WHERE m.user_id = $1
ORDER BY lower(t.name), t.id;

-- Who answers on each of these app channels: the word each is called by, and
-- its agent. The one with no word goes by its agent's name, and is first.
-- name: ListDeviceBots :many
SELECT sqlc.embed(b), a.name AS agent_name
FROM bots b JOIN agents a ON a.id = b.agent_id AND a.team_id = b.team_id
WHERE b.channel_id = ANY (sqlc.arg('channel_ids')::uuid[])
ORDER BY b.channel_id, b.trigger_word NULLS FIRST, b.id;

-- A device that is linked, by whose it is: what a schedule on it is made with.
-- name: GetLinkedDevice :one
SELECT d.id, d.name, d.channel_id, c.name AS channel_name FROM devices d
JOIN channels c ON c.id = d.channel_id
WHERE d.id = sqlc.arg('id')::uuid AND d.team_id = sqlc.arg('team_id')::uuid AND d.user_id = sqlc.arg('user_id')::uuid
  AND d.key_hash IS NOT NULL;

-- A linked device, held so that no sign-out comes before this commits: FOR SHARE,
-- as a sign-out takes FOR NO KEY UPDATE, which KEY SHARE lets by. It is taken
-- before a schedule that is active, as a sign-out takes the two in that order
-- (devices_pause_schedules).
-- name: HoldLinkedDevice :one
SELECT id FROM devices WHERE id = sqlc.arg('id')::uuid AND key_hash IS NOT NULL FOR SHARE;

-- As that, with no lock, for one that holds the schedule already: a sign-out
-- that is still to commit pauses it after.
-- name: DeviceIsLinked :one
SELECT EXISTS (SELECT 1 FROM devices WHERE id = sqlc.arg('id')::uuid AND key_hash IS NOT NULL)::bool AS linked;
