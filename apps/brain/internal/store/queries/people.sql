-- ListTeamPeople is a team's people: its members, each with their role,
-- whether a channel let them in (channel_user) rather than their own sign-in,
-- and when they last said something on one of the team's channels. An answer
-- (a tap, a vote) is no saying. Ordered by the name shown, then id, which the
-- cursor carries both of: names repeat.
--
-- channel_id keeps those with an account on that channel, which must be the
-- team's: another team's keeps nobody. q matches the name or the email
-- anywhere in it, in any case.
-- name: ListTeamPeople :many
SELECT u.id, u.name, u.email, tm.role,
       (u.issuer = 'openarity:channel')::bool AS channel_user,
       lower(COALESCE(u.name, u.email, u.subject))::text AS sort_name,
       last.received_at AS last_spoke_at
FROM team_members tm
JOIN users u ON u.id = tm.user_id
-- Their newest message, found down messages_user_received_idx: the first of
-- theirs on one of this team's channels.
LEFT JOIN messages last ON last.id = (
    SELECT m.id FROM messages m
    JOIN channels c ON c.id = m.channel_id
    WHERE m.user_id = u.id AND c.team_id = tm.team_id AND NOT m.answer
    ORDER BY m.received_at DESC, m.id DESC
    LIMIT 1)
WHERE tm.team_id = sqlc.arg('team_id')
  AND strpos(lower(COALESCE(u.name, '') || ' ' || COALESCE(u.email, '')), lower(sqlc.arg('q')::text)) > 0
  AND (NOT sqlc.arg('use_kind')::bool OR (u.issuer = 'openarity:channel') = sqlc.arg('channel_users')::bool)
  AND (sqlc.narg('channel_id')::uuid IS NULL OR EXISTS (
       SELECT 1 FROM channel_senders cs
       JOIN channels c ON c.id = cs.channel_id AND c.team_id = tm.team_id
       WHERE cs.user_id = u.id AND cs.channel_id = sqlc.narg('channel_id')::uuid))
  AND (NOT sqlc.arg('use_cursor')::bool
       OR (lower(COALESCE(u.name, u.email, u.subject)), u.id)
          > (sqlc.arg('after_name')::text, sqlc.arg('after_id')::uuid))
ORDER BY lower(COALESCE(u.name, u.email, u.subject)), u.id
LIMIT sqlc.arg('page_size');

-- ListPeopleAccounts is the accounts of some of a team's people on its
-- channels: who each is on Slack, Telegram or WhatsApp. Only the team's own
-- channels, though a person who signs in may belong to other teams too.
-- name: ListPeopleAccounts :many
SELECT cs.user_id, cs.channel_id, c.name AS channel_name, c.provider, cs.sender_ref
FROM channel_senders cs
JOIN channels c ON c.id = cs.channel_id
WHERE c.team_id = sqlc.arg('team_id') AND cs.user_id = ANY(sqlc.arg('user_ids')::uuid[])
ORDER BY cs.user_id, lower(c.name), cs.sender_ref;
