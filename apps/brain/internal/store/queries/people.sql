-- ListTeamPeople is a team's people: its members, each with their role,
-- whether a channel let them in (channel_user) rather than their own sign-in,
-- and when they last said something on one of the team's channels, or on
-- channel_id's alone when the list is narrowed to it. An answer (a tap, a
-- vote) is no saying. Ordered by the name shown (the name, else the email;
-- an empty name counts as none, which is only defensive: users_name_bounded
-- refuses one; never the sign-in subject),
-- then id, which the cursor carries both of: names repeat.
--
-- channel_id keeps those with an account on that channel, which must be the
-- team's: another team's keeps nobody. q matches the name or the email
-- anywhere in either, in any case. channel_users, when given, keeps only the
-- people a channel let in (true) or only those who sign in (false).
--
-- The page is cut first and only its rows look up when they last spoke, so a
-- page costs one sort of the team's members and at most page_size lookups.
-- name: ListTeamPeople :many
WITH page AS (
    SELECT p.id, p.shown_name, p.email, p.role, p.channel_user, p.sort_name
    FROM (
        SELECT n.*, lower(n.shown_name) AS sort_name
        FROM (
            SELECT u.id, u.email, tm.role,
                   COALESCE(NULLIF(u.name, ''), NULLIF(u.email, ''), '') AS shown_name,
                   (u.issuer = 'openarity:channel') AS channel_user,
                   lower(COALESCE(u.name, '')) AS lower_name,
                   lower(COALESCE(u.email, '')) AS lower_email
            FROM team_members tm
            JOIN users u ON u.id = tm.user_id
            WHERE tm.team_id = sqlc.arg('team_id')
        ) n
    ) p
    WHERE (strpos(p.lower_name, lower(sqlc.arg('q')::text)) > 0
           OR strpos(p.lower_email, lower(sqlc.arg('q')::text)) > 0)
      AND (sqlc.narg('channel_users')::bool IS NULL OR p.channel_user = sqlc.narg('channel_users')::bool)
      AND (sqlc.narg('channel_id')::uuid IS NULL OR EXISTS (
           SELECT 1 FROM channel_senders cs
           JOIN channels c ON c.id = cs.channel_id AND c.team_id = sqlc.arg('team_id')
           WHERE cs.user_id = p.id AND cs.channel_id = sqlc.narg('channel_id')::uuid))
      AND (NOT sqlc.arg('use_cursor')::bool
           OR (p.sort_name, p.id) > (sqlc.arg('after_name')::text, sqlc.arg('after_id')::uuid))
    ORDER BY p.sort_name, p.id
    LIMIT sqlc.arg('page_size')
)
SELECT page.id, page.shown_name::text AS name, page.email, page.role,
       page.channel_user::bool AS channel_user, page.sort_name::text AS sort_name,
       last.received_at AS last_spoke_at
FROM page
-- Their newest message, found down messages_user_spoke_idx, which holds only
-- messages that are no answer: the first of theirs on the channel, or on one
-- of the team's.
LEFT JOIN messages last ON last.id = (
    SELECT m.id FROM messages m
    JOIN channels c ON c.id = m.channel_id
    WHERE m.user_id = page.id AND NOT m.answer AND c.team_id = sqlc.arg('team_id')
      AND (sqlc.narg('channel_id')::uuid IS NULL OR m.channel_id = sqlc.narg('channel_id')::uuid)
    ORDER BY m.received_at DESC, m.id DESC
    LIMIT 1)
ORDER BY page.sort_name, page.id;

-- ListPeopleAccounts is the accounts of some of a team's people on its
-- channels: who each is on Slack, Telegram or WhatsApp. Only the team's own
-- channels, though a person who signs in may belong to other teams too.
-- name: ListPeopleAccounts :many
SELECT cs.user_id, cs.channel_id, c.name AS channel_name, c.provider, cs.sender_ref
FROM channel_senders cs
JOIN channels c ON c.id = cs.channel_id
WHERE c.team_id = sqlc.arg('team_id') AND cs.user_id = ANY(sqlc.arg('user_ids')::uuid[])
ORDER BY cs.user_id, lower(c.name), cs.sender_ref;
