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
-- chats adds whoever else is in the team's chats: an account not let in, or let
-- in as someone who has left the team, once
-- however many chats of its channel it is in, with user_id null, its id the
-- first of its entries there, and wrote_at when it last wrote, to the hour
-- (the epoch for never, and for every member). Only one with a name, still in a chat, and never the channel's own
-- bots; and none when channel_users is given, as nobody let them in. bots
-- keeps other companies' bots alone, let in or not.
--
-- The page is cut first and only its rows look up when they last spoke. Without
-- chats a page costs one sort of the team's people and at most page_size
-- lookups. With it, every page also reads everyone in the team's chats and
-- works out what each account goes by, once: they are sorted by a name that no
-- column keeps.
-- name: ListTeamPeople :many
WITH entries AS (
    -- An account goes by one name in most of its chats, so it is read once here
    -- and what costs more, whether it is a name, asked of few.
    SELECT min(p.id::text) AS id, c.channel_id, p.sender_ref, p.name, max(p.wrote_at) AS wrote_at
    FROM channels ch
    JOIN chats c ON c.channel_id = ch.id
    JOIN chat_people p ON p.chat_id = c.id AND p.left_at IS NULL
    WHERE sqlc.arg('chats')::bool AND sqlc.narg('channel_users')::bool IS NULL
      AND ch.team_id = sqlc.arg('team_id')
      AND (sqlc.narg('channel_id')::uuid IS NULL OR ch.id = sqlc.narg('channel_id')::uuid)
      AND (NOT sqlc.arg('bots')::bool OR p.is_bot)
      AND NOT EXISTS (SELECT 1 FROM bots b WHERE b.channel_id = c.channel_id
                                             AND lower(b.bot_ref) IN (lower(p.sender_ref), lower(p.mention_ref)))
    GROUP BY c.channel_id, p.sender_ref, p.name
), accounts AS (
    -- By the name they go by where they wrote last, of those they have one in.
    SELECT min(n.id)::uuid AS id, n.channel_id, max(n.wrote_at) AS wrote_at,
           (array_agg(n.name ORDER BY (n.name <> '') DESC, n.wrote_at DESC NULLS LAST, n.id))[1] AS name
    FROM (
        SELECT e.id, e.channel_id, e.sender_ref, e.wrote_at, chat_name(e.name, e.sender_ref, NULL, NULL, NULL) AS name
        FROM entries e
        WHERE NOT EXISTS (SELECT 1 FROM channel_senders cs
                          JOIN team_members tm ON tm.team_id = sqlc.arg('team_id') AND tm.user_id = cs.user_id
                          WHERE cs.channel_id = e.channel_id AND cs.sender_ref = e.sender_ref)
    ) n
    GROUP BY n.channel_id, n.sender_ref
), page AS (
    SELECT p.*
    FROM (
        SELECT n.*, lower(n.shown_name) AS sort_name
        FROM (
            SELECT u.id, u.id AS user_id, NULL::uuid AS channel_id, NULL::timestamptz AS wrote_at,
                   COALESCE(NULLIF(u.name, ''), NULLIF(u.email, ''), '') AS shown_name,
                   (u.issuer = 'openarity:channel') AS channel_user,
                   lower(COALESCE(u.name, '')) AS lower_name,
                   lower(COALESCE(u.email, '')) AS lower_email
            FROM team_members tm
            JOIN users u ON u.id = tm.user_id
            WHERE tm.team_id = sqlc.arg('team_id')
              AND (NOT sqlc.arg('bots')::bool OR u.id IN (
                   SELECT cs.user_id FROM channel_senders cs
                   JOIN channels ch ON ch.id = cs.channel_id AND ch.team_id = sqlc.arg('team_id')
                   JOIN chats c ON c.channel_id = cs.channel_id
                   JOIN chat_people p ON p.chat_id = c.id AND p.sender_ref = cs.sender_ref
                   WHERE p.is_bot))
            UNION ALL
            SELECT a.id, NULL, a.channel_id, a.wrote_at, a.name, false, lower(a.name), ''
            FROM accounts a
            WHERE a.name <> ''
        ) n
    ) p
    WHERE (strpos(p.lower_name, lower(sqlc.arg('q')::text)) > 0
           OR strpos(p.lower_email, lower(sqlc.arg('q')::text)) > 0)
      AND (sqlc.narg('channel_users')::bool IS NULL OR p.channel_user = sqlc.narg('channel_users')::bool)
      AND (sqlc.narg('channel_id')::uuid IS NULL OR p.user_id IS NULL OR EXISTS (
           SELECT 1 FROM channel_senders cs
           JOIN channels c ON c.id = cs.channel_id AND c.team_id = sqlc.arg('team_id')
           WHERE cs.user_id = p.user_id AND cs.channel_id = sqlc.narg('channel_id')::uuid))
      AND (NOT sqlc.arg('use_cursor')::bool
           OR (p.sort_name, p.id) > (sqlc.arg('after_name')::text, sqlc.arg('after_id')::uuid))
    ORDER BY p.sort_name, p.id
    LIMIT sqlc.arg('page_size')
)
SELECT page.id::uuid AS id, u.id AS user_id, page.shown_name::text AS name, u.email, u.subject, tm.role,
       page.channel_user::bool AS channel_user, page.sort_name::text AS sort_name,
       last.received_at AS last_spoke_at, coalesce(page.wrote_at, 'epoch')::timestamptz AS wrote_at,
       ch.id AS channel_id, ch.name AS channel_name, ch.provider
FROM page
LEFT JOIN users u ON u.id = page.user_id
LEFT JOIN team_members tm ON tm.team_id = sqlc.arg('team_id') AND tm.user_id = page.user_id
LEFT JOIN channels ch ON ch.id = page.channel_id
-- Their newest message, found down messages_user_spoke_idx, which holds only
-- messages that are no answer: the first of theirs on the channel, or on one
-- of the team's.
LEFT JOIN messages last ON last.id = (
    SELECT m.id FROM messages m
    JOIN channels c ON c.id = m.channel_id
    WHERE m.user_id = page.user_id AND NOT m.answer AND c.team_id = sqlc.arg('team_id')
      AND (sqlc.narg('channel_id')::uuid IS NULL OR m.channel_id = sqlc.narg('channel_id')::uuid)
    ORDER BY m.received_at DESC, m.id DESC
    LIMIT 1)
ORDER BY page.sort_name, page.id;

-- What agents know of some of the team's people, members by their user and
-- others by their entry in a chat: an entry of theirs, whether they are a bot,
-- how many lines hold today and the newest of them. Nothing for a member in
-- no chat.
-- name: KnownOfTeamPeople :many
WITH entries AS (
    SELECT cs.user_id AS id, p.id AS person_id, p.is_bot
    FROM channel_senders cs
    JOIN channels ch ON ch.id = cs.channel_id
    JOIN chats c ON c.channel_id = cs.channel_id
    JOIN chat_people p ON p.chat_id = c.id AND p.sender_ref = cs.sender_ref
    WHERE ch.team_id = sqlc.arg('team_id')::uuid AND cs.user_id = ANY(sqlc.arg('users')::uuid[])
    UNION ALL
    SELECT f.id, p.id, p.is_bot
    FROM chat_people f
    JOIN chats k ON k.id = f.chat_id
    JOIN chats c ON c.channel_id = k.channel_id
    JOIN chat_people p ON p.chat_id = c.id AND p.sender_ref = f.sender_ref
    WHERE k.team_id = sqlc.arg('team_id')::uuid AND f.id = ANY(sqlc.arg('people')::uuid[])
)
SELECT e.id, min(e.person_id::text)::uuid AS person_id, bool_or(e.is_bot)::bool AS is_bot, count(m.id) AS total,
       coalesce((array_agg(m.text ORDER BY m.created_at DESC, m.id DESC) FILTER (WHERE m.id IS NOT NULL))[1], '')::text AS latest
FROM entries e
LEFT JOIN memories m ON m.person_id = e.person_id AND m.scope = 'about' AND m.status = 'active'
     AND (m.valid_until IS NULL OR m.valid_until >= sqlc.arg('today')::date)
GROUP BY e.id;

-- ListPeopleAccounts is the accounts of some of a team's people on its
-- channels: who each is on Slack, Telegram or WhatsApp. Only the team's own
-- channels, though a person who signs in may belong to other teams too.
-- name: ListPeopleAccounts :many
SELECT cs.user_id, cs.channel_id, c.name AS channel_name, c.provider, cs.sender_ref
FROM channel_senders cs
JOIN channels c ON c.id = cs.channel_id
WHERE c.team_id = sqlc.arg('team_id') AND cs.user_id = ANY(sqlc.arg('user_ids')::uuid[])
ORDER BY cs.user_id, lower(c.name), cs.sender_ref;
