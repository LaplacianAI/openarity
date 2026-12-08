-- name: UpsertUser :one
INSERT INTO users (issuer, subject, email)
VALUES ($1, $2, $3)
ON CONFLICT (issuer, subject) DO UPDATE
SET email      = EXCLUDED.email,
    updated_at = now()
RETURNING *;

-- name: LockFirstUserBootstrap :exec
-- Serialises the check-then-promote below. Without it two logins arriving
-- together both read "no super admin" and both promote, because they update
-- different rows and so never contend for a row lock. Transaction-scoped, so
-- it is released by the commit that writes the grant.
SELECT pg_advisory_xact_lock(sqlc.arg('key')::bigint);

-- name: AnySuperAdmin :one
-- Whether anybody holds the grant. Asked before promoting, so it must be the
-- whole table rather than one row: the guard is "this install has no admin",
-- not "this user is not one".
SELECT EXISTS (SELECT 1 FROM users WHERE is_super_admin) AS present;

-- name: PromoteToSuperAdmin :one
UPDATE users SET is_super_admin = true, updated_at = now()
WHERE id = $1
RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: ListUsers :many
SELECT id, issuer, subject, email
FROM users
WHERE (NOT sqlc.arg('use_subject')::bool OR subject = sqlc.arg('subject')::text)
  AND (NOT sqlc.arg('use_cursor')::bool
       OR (subject, id) > (sqlc.arg('after_subject')::text, sqlc.arg('after_id')::uuid))
ORDER BY subject, id
LIMIT sqlc.arg('page_size');

-- name: FindUsersBySubject :many
SELECT id, issuer, subject, email
FROM users
WHERE subject = sqlc.arg('subject')::text
ORDER BY id
LIMIT sqlc.arg('page_size');

-- name: ListUserIssuers :many
SELECT DISTINCT issuer FROM users ORDER BY issuer;

-- CarryUser hands everything a user had to another: every column naming
-- them, but team_members and channel_senders, which the caller settles, and
-- mcp_oauth_pending, a sign-in in flight, which their delete takes. A rating
-- the new user already gave on the same run stays, and the old one goes with
-- their delete. One statement: each CTE updates rows of a table of its own,
-- and nothing fires on an update of any of them. TestEveryForeignKeyToUsers
-- IsCarried holds this list to the schema.
-- A table that adds a column naming a user adds it here, in a CTE of its
-- own (one per table: a table updated twice in one statement keeps one of
-- the two), with any unique key it would break handled as run_feedback's
-- is; or names it in TestEveryForeignKeyToUsersIsCarried with the reason.
-- name: CarryUser :exec
WITH messages_ AS (
    UPDATE messages SET user_id = sqlc.arg('to_user')::uuid WHERE user_id = sqlc.arg('from_user')::uuid
), sessions_ AS (
    UPDATE sessions SET user_id = sqlc.arg('to_user')::uuid WHERE user_id = sqlc.arg('from_user')::uuid
), runs_ AS (
    UPDATE runs SET user_id = sqlc.arg('to_user')::uuid WHERE user_id = sqlc.arg('from_user')::uuid
), schedules_ AS (
    UPDATE schedules SET created_by = sqlc.arg('to_user')::uuid WHERE created_by = sqlc.arg('from_user')::uuid
), watchers_ AS (
    UPDATE watchers SET created_by = sqlc.arg('to_user')::uuid WHERE created_by = sqlc.arg('from_user')::uuid
), memories_ AS (
    UPDATE memories SET
        user_id    = CASE WHEN user_id    = sqlc.arg('from_user')::uuid THEN sqlc.arg('to_user')::uuid ELSE user_id END,
        created_by = CASE WHEN created_by = sqlc.arg('from_user')::uuid THEN sqlc.arg('to_user')::uuid ELSE created_by END,
        changed_by = CASE WHEN changed_by = sqlc.arg('from_user')::uuid THEN sqlc.arg('to_user')::uuid ELSE changed_by END
    WHERE sqlc.arg('from_user')::uuid IN (user_id, created_by, changed_by)
), memory_requests_ AS (
    UPDATE memory_requests SET user_id = sqlc.arg('to_user')::uuid WHERE user_id = sqlc.arg('from_user')::uuid
), run_feedback_ AS (
    UPDATE run_feedback f SET user_id = sqlc.arg('to_user')::uuid
    WHERE f.user_id = sqlc.arg('from_user')::uuid
      AND NOT EXISTS (SELECT 1 FROM run_feedback g WHERE g.run_id = f.run_id AND g.user_id = sqlc.arg('to_user')::uuid)
), approvals_ AS (
    UPDATE approvals SET
        requested_for = CASE WHEN requested_for = sqlc.arg('from_user')::uuid THEN sqlc.arg('to_user')::uuid ELSE requested_for END,
        decided_by    = CASE WHEN decided_by    = sqlc.arg('from_user')::uuid THEN sqlc.arg('to_user')::uuid ELSE decided_by END
    WHERE sqlc.arg('from_user')::uuid IN (requested_for, decided_by)
), questions_ AS (
    UPDATE questions SET answered_by = sqlc.arg('to_user')::uuid WHERE answered_by = sqlc.arg('from_user')::uuid
), proposals_ AS (
    UPDATE proposals SET applied_by = sqlc.arg('to_user')::uuid WHERE applied_by = sqlc.arg('from_user')::uuid
), improvement_proposals_ AS (
    UPDATE improvement_proposals SET
        decided_by  = CASE WHEN decided_by  = sqlc.arg('from_user')::uuid THEN sqlc.arg('to_user')::uuid ELSE decided_by END,
        reverted_by = CASE WHEN reverted_by = sqlc.arg('from_user')::uuid THEN sqlc.arg('to_user')::uuid ELSE reverted_by END
    WHERE sqlc.arg('from_user')::uuid IN (decided_by, reverted_by)
), improvement_watches_ AS (
    UPDATE improvement_watches SET cleared_by = sqlc.arg('to_user')::uuid WHERE cleared_by = sqlc.arg('from_user')::uuid
)
UPDATE mcp_oauth_connections SET connected_by = sqlc.arg('to_user')::uuid WHERE connected_by = sqlc.arg('from_user')::uuid;

-- UserNameClashes are the schedules and watchers of from_user whose names
-- to_user already has in the same team: carried, they would break the
-- one-name-a-maker rule.
-- name: UserNameClashes :many
SELECT 'schedule'::text AS kind, s.name,
       (SELECT u.name FROM users u WHERE u.id = sqlc.arg('to_user')::uuid) AS to_name
FROM schedules s
WHERE s.created_by = sqlc.arg('from_user')::uuid AND s.status <> 'deleted'
  AND EXISTS (SELECT 1 FROM schedules t
              WHERE t.team_id = s.team_id AND t.created_by = sqlc.arg('to_user')::uuid
                AND lower(t.name) = lower(s.name) AND t.status <> 'deleted')
UNION ALL
SELECT 'watcher'::text, w.name,
       (SELECT u.name FROM users u WHERE u.id = sqlc.arg('to_user')::uuid)
FROM watchers w
WHERE w.created_by = sqlc.arg('from_user')::uuid AND w.status <> 'deleted'
  AND EXISTS (SELECT 1 FROM watchers t
              WHERE t.team_id = w.team_id AND t.created_by = sqlc.arg('to_user')::uuid
                AND lower(t.name) = lower(w.name) AND t.status <> 'deleted')
ORDER BY 1, 2;

-- UserHistory is what a user has that a move would hand on: whether they
-- are a channel user and through how many senders they speak, and whether
-- anything is theirs alone to read: a direct conversation, what is
-- remembered about them, or what they asked to be remembered.
-- name: UserHistory :one
SELECT (u.issuer = 'openarity:channel')::bool AS channel_user,
       (SELECT count(*) FROM channel_senders cs WHERE cs.user_id = u.id)::int AS senders,
       (EXISTS (SELECT 1 FROM sessions s WHERE s.user_id = sqlc.arg('user_id')::uuid)
        OR EXISTS (SELECT 1 FROM memories r WHERE r.user_id = sqlc.arg('user_id')::uuid)
        OR EXISTS (SELECT 1 FROM memory_requests q WHERE q.user_id = sqlc.arg('user_id')::uuid))::bool AS private
FROM users u WHERE u.id = sqlc.arg('user_id')::uuid;

-- LockUsers holds the users a sender's move settles until the transaction
-- ends, in id order. It is taken before the binding is written: that write
-- shares the new user's row through its foreign key, and two moves into one
-- user that each shared it first would each wait on the other to upgrade.
-- A schedule, watcher or message naming one of them waits as well, as its
-- foreign key shares the row: a name checked stays checked, and nothing
-- they say is written between the check that they said nothing and their
-- delete.
-- name: LockUsers :exec
SELECT id FROM users WHERE id = ANY(sqlc.arg('ids')::uuid[]) ORDER BY id FOR UPDATE;

-- LockUsersAndChannelUser is LockUsers with the channel user a sender
-- approved as someone new is keyed to, when they exist already, in the same
-- id order. One made by this approval is locked by its insert.
-- name: LockUsersAndChannelUser :exec
SELECT id FROM users
WHERE id = ANY(sqlc.arg('ids')::uuid[])
   OR (issuer = 'openarity:channel' AND subject = sqlc.arg('subject')::text)
ORDER BY id FOR UPDATE;
