-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A channel user nobody speaks as is settled as the store now settles one
-- whose last sender goes: deleted when nothing names them, else kept out of
-- their teams with what those teams remember about them and what they asked
-- those teams to remember about them, as a member removed is. Deleting a channel
-- took its senders and left its channel users members, admins among them;
-- this settles those already left. Idempotent: a second run finds nobody.
-- The rule is a copy of DeleteLostChannelUser's (queries/senders.sql) as it
-- stood when this was written. A migration runs once, so a later change to
-- that query is not made here: it needs a migration of its own if users it
-- would settle differently already exist.
DELETE FROM users u
WHERE u.issuer = 'openarity:channel'
  AND NOT EXISTS (SELECT 1 FROM channel_senders cs WHERE cs.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM schedules sc WHERE sc.created_by = u.id)
  AND NOT EXISTS (SELECT 1 FROM watchers w WHERE w.created_by = u.id)
  AND NOT EXISTS (SELECT 1 FROM run_feedback f WHERE f.user_id = u.id);

WITH gone AS (
    DELETE FROM team_members tm USING users u
    WHERE tm.user_id = u.id AND u.issuer = 'openarity:channel'
      AND NOT EXISTS (SELECT 1 FROM channel_senders cs WHERE cs.user_id = u.id)
    RETURNING tm.team_id, tm.user_id
), requests AS (
    DELETE FROM memory_requests r USING gone
    WHERE r.team_id = gone.team_id AND r.scope = 'user' AND r.user_id = gone.user_id
)
DELETE FROM memories m USING gone
WHERE m.team_id = gone.team_id AND m.scope = 'user' AND m.user_id = gone.user_id;

-- +goose Down
-- What was deleted is not brought back: those users spoke for nobody.
SELECT 1;
