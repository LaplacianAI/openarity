-- Every request of someone signed in goes through here. A name they chose is
-- theirs until they clear it; else it follows the provider's, and a token with
-- none, as one from another client may be, leaves it as it was.
-- name: UpsertUser :one
INSERT INTO users (issuer, subject, email, name)
VALUES (sqlc.arg('issuer'), sqlc.arg('subject'), sqlc.narg('email'), sqlc.narg('name'))
ON CONFLICT (issuer, subject) DO UPDATE
SET email      = EXCLUDED.email,
    name       = CASE WHEN users.name_chosen THEN users.name ELSE coalesce(EXCLUDED.name, users.name) END,
    updated_at = now()
RETURNING *;

-- What someone is called by, as they chose it, or as their sign-in gives it
-- once they no longer choose one.
-- name: SetUserName :execrows
UPDATE users SET name = sqlc.narg('name'), name_chosen = sqlc.arg('chosen'), updated_at = now()
WHERE id = sqlc.arg('id')::uuid;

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
SELECT id, issuer, subject, email, name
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
), agent_steers_ AS (
    UPDATE agent_steers SET user_id = sqlc.arg('to_user')::uuid WHERE user_id = sqlc.arg('from_user')::uuid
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
), chains_ AS (
    UPDATE chains SET stopped_by = sqlc.arg('to_user')::uuid WHERE stopped_by = sqlc.arg('from_user')::uuid
), devices_ AS (
    UPDATE devices SET
        user_id       = CASE WHEN user_id       = sqlc.arg('from_user')::uuid THEN sqlc.arg('to_user')::uuid ELSE user_id END,
        signed_out_by = CASE WHEN signed_out_by = sqlc.arg('from_user')::uuid THEN sqlc.arg('to_user')::uuid ELSE signed_out_by END
    WHERE sqlc.arg('from_user')::uuid IN (user_id, signed_out_by)
)
UPDATE mcp_oauth_connections SET connected_by = sqlc.arg('to_user')::uuid WHERE connected_by = sqlc.arg('from_user')::uuid;

-- DropLeftRatings deletes the ratings a carry left a user: those of runs
-- the new user rated too, whose rating stays. Left, they would keep the
-- emptied user from being deleted.
-- name: DropLeftRatings :exec
DELETE FROM run_feedback WHERE user_id = $1;

-- UserNameClashes are the schedules and watchers of from_user whose names
-- to_user already has in the same team: carried, they would break the
-- one-name-a-maker rule.
-- name: UserNameClashes :many
SELECT c.kind, c.name, u.name AS to_name
FROM (
    SELECT 'schedule'::text AS kind, s.name
    FROM schedules s
    WHERE s.created_by = sqlc.arg('from_user')::uuid AND s.status <> 'deleted'
      AND EXISTS (SELECT 1 FROM schedules t
                  WHERE t.team_id = s.team_id AND t.created_by = sqlc.arg('to_user')::uuid
                    AND lower(t.name) = lower(s.name) AND t.status <> 'deleted')
    UNION ALL
    SELECT 'watcher'::text, w.name
    FROM watchers w
    WHERE w.created_by = sqlc.arg('from_user')::uuid AND w.status <> 'deleted'
      AND EXISTS (SELECT 1 FROM watchers t
                  WHERE t.team_id = w.team_id AND t.created_by = sqlc.arg('to_user')::uuid
                    AND lower(t.name) = lower(w.name) AND t.status <> 'deleted')
) c
CROSS JOIN users u
WHERE u.id = sqlc.arg('to_user')::uuid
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

-- LockUsers holds the users a sender's bind, unbind or channel's delete
-- settles until the transaction ends, in id order, and is the users it
-- found: one deleted meanwhile is not among them. It is taken before the
-- binding is written, after the channel and the team (ShareChannel,
-- KeyShareTeam) and before memberships and senders, as every path that
-- takes more than one of those takes them. A schedule, watcher or message
-- naming one of them waits too, as its foreign key shares the row: a name
-- checked stays checked, and nothing naming them is written between the
-- check that nothing does and their delete.
-- name: LockUsers :many
SELECT id FROM users WHERE id = ANY(sqlc.arg('ids')::uuid[]) ORDER BY id FOR UPDATE;

-- LockChannelUser is LockUsers for one user, when they are a channel user:
-- a member removed is deleted only then, and a user who logs in is not
-- held up.
-- name: LockChannelUser :exec
SELECT id FROM users WHERE id = $1 AND issuer = 'openarity:channel' FOR UPDATE;

-- KeyShareUser holds a user before any row that names them is written or
-- read under lock: a memory about them, before their membership; a message
-- they sent, before its conversation. None of them is that user deleted
-- meanwhile, and a bind moving them waits for it, or it for the bind.
-- name: KeyShareUser :one
SELECT id FROM users WHERE id = $1 FOR KEY SHARE;

-- TryKeyShareUser is KeyShareUser for a caller that already holds a row a
-- bind would rewrite, a schedule or watcher it claimed: no row is a user
-- held by a bind (or gone), and the caller lets go and tries again rather
-- than wait on a bind that waits on it.
-- name: TryKeyShareUser :one
SELECT id FROM users WHERE id = $1 FOR KEY SHARE SKIP LOCKED;

-- LockUsersAndChannelUser is LockUsers with the channel user a sender
-- approved as someone new is keyed to, when they exist already, in the same
-- id order. One made by this approval is locked by its insert.
-- name: LockUsersAndChannelUser :exec
SELECT id FROM users
WHERE id = ANY(sqlc.arg('ids')::uuid[])
   OR (issuer = 'openarity:channel' AND subject = sqlc.arg('subject')::text)
ORDER BY id FOR UPDATE;
