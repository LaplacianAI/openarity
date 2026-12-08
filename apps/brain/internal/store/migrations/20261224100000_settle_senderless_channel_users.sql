-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A channel user nobody speaks as is settled as the store now settles one
-- whose last sender goes: deleted when they said nothing, else kept out of
-- their teams with what those teams remember about them. Deleting a channel
-- took its senders and left its channel users members, admins among them;
-- this settles those already left. Idempotent: a second run finds nobody.
DELETE FROM users u
WHERE u.issuer = 'openarity:channel'
  AND NOT EXISTS (SELECT 1 FROM channel_senders cs WHERE cs.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.user_id = u.id);

WITH gone AS (
    DELETE FROM team_members tm USING users u
    WHERE tm.user_id = u.id AND u.issuer = 'openarity:channel'
      AND NOT EXISTS (SELECT 1 FROM channel_senders cs WHERE cs.user_id = u.id)
    RETURNING tm.team_id, tm.user_id
)
DELETE FROM memories m USING gone
WHERE m.team_id = gone.team_id AND m.scope = 'user' AND m.user_id = gone.user_id;

-- +goose Down
-- What was deleted is not brought back: those users spoke for nobody.
SELECT 1;
