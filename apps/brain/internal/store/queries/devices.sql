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

-- What goes on with words said on a signed-out device: each top-level run
-- that took some, or is the one that will read them, and is not asked to stop
-- yet; and, in its place, the chain such a run is in, while that has a run at
-- work or a hand-over on its way. by and who are who signed it out, for the
-- chain's own line. None for a device still linked.
-- name: ListSignedOutDeviceWork :many
WITH said AS (
    SELECT a.transcript, a.consumed_by, d.signed_out_by
    FROM devices d
    JOIN messages m ON m.device_id = d.id
    JOIN message_asks a ON a.message_id = m.id
    WHERE d.id = sqlc.arg('device_id')::uuid AND d.key_hash IS NULL
), work AS (
    SELECT root.id, root.chain_id, said.signed_out_by
    FROM said JOIN runs t ON t.id = said.consumed_by JOIN runs root ON root.id = t.root_run_id
    UNION
    SELECT r.id, r.chain_id, said.signed_out_by
    FROM said JOIN runs r ON r.transcript = said.transcript AND r.parent_run_id IS NULL
                         AND r.status IN ('queued', 'running', 'waiting')
    WHERE said.consumed_by IS NULL
)
SELECT DISTINCT coalesce(work.chain_id, work.id)::uuid AS id, (work.chain_id IS NOT NULL)::bool AS is_chain,
       work.signed_out_by AS by, coalesce(account_name(u.name, u.issuer, u.subject), '')::text AS who
FROM work
JOIN runs r ON r.id = work.id
LEFT JOIN users u ON u.id = work.signed_out_by
WHERE CASE WHEN work.chain_id IS NULL
           THEN r.status IN ('queued', 'running', 'waiting') AND r.cancel_requested_at IS NULL
           ELSE EXISTS (SELECT 1 FROM runs c WHERE c.chain_id = work.chain_id AND c.parent_run_id IS NULL
                                               AND c.status IN ('queued', 'running', 'waiting')
                                               AND c.cancel_requested_at IS NULL)
             OR EXISTS (SELECT 1 FROM handovers h WHERE h.chain_id = work.chain_id AND h.state = 'pending') END;

-- Whether a run is at work on words said on a device that was signed out
-- since: what was begun there hands nothing on.
-- name: FromSignedOutDevice :one
SELECT EXISTS (
    SELECT 1 FROM runs f
    JOIN runs t ON t.root_run_id = f.root_run_id
    JOIN message_asks a ON a.consumed_by = t.id
    JOIN messages m ON m.id = a.message_id
    JOIN devices d ON d.id = m.device_id AND d.signed_out_at IS NOT NULL
    WHERE f.id = sqlc.arg('run_id')::uuid
)::bool AS signed_out;

-- The chat a person has on an app channel: one, on all their devices. No
-- row: nothing was said in it yet. event_seq is the last of its events.
-- name: DeviceChat :one
SELECT id, event_seq FROM sessions
WHERE channel_id = sqlc.arg('channel_id')::uuid AND user_id = sqlc.arg('user_id')::uuid
  AND kind = 'direct' AND status = 'open' AND schedule_id IS NULL AND watcher_id IS NULL
ORDER BY started_at, id
LIMIT 1;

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

-- Whether an answer is still being written: to a message (some agent it asks
-- has not taken it, or is at work on it), or by a run. A run is at work
-- until it is over or stops for a person, who then has the word; one that
-- waits for room, or for its own delegates, goes on by itself. A delegate
-- that took the message is its root's work. One that handed its work on is
-- answered by whoever has it now, so the runs of its chain count, and a
-- hand-over on its way. Asked before each read of a stream, so the runs are
-- found by id, never by a scan.
-- name: StillAnswering :one
WITH took AS (
    SELECT root.id, root.chain_id FROM runs root
    WHERE root.id = ANY (ARRAY(SELECT t.root_run_id FROM message_asks k
                               JOIN runs t ON t.id = k.consumed_by
                               WHERE k.message_id = sqlc.narg('message_id')::uuid)
                         || sqlc.narg('run_id')::uuid)
), working AS (
    SELECT id FROM took
    UNION
    SELECT c.id FROM took JOIN runs c ON c.chain_id = took.chain_id AND c.parent_run_id IS NULL
)
SELECT (EXISTS (SELECT 1 FROM message_asks k
                WHERE k.message_id = sqlc.narg('message_id')::uuid AND k.consumed_by IS NULL)
     OR EXISTS (SELECT 1 FROM working JOIN runs root ON root.id = working.id
                WHERE root.finished_at IS NULL
                  AND NOT (root.status = 'waiting' AND root.waiting_for IN ('approval', 'question')))
     OR EXISTS (SELECT 1 FROM took JOIN handovers h ON h.chain_id = took.chain_id AND h.state = 'pending'))::bool;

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
-- its agent. The one with no word hears whatever calls nobody, and is first.
-- name: ListDeviceBots :many
SELECT sqlc.embed(b), a.name AS agent_name
FROM bots b JOIN agents a ON a.id = b.agent_id AND a.team_id = b.team_id
WHERE b.channel_id = ANY (sqlc.arg('channel_ids')::uuid[])
ORDER BY b.channel_id, b.trigger_word NULLS FIRST, b.id;
