-- Chats and who is in them (20261231094800_chats.sql).

-- Someone who wrote in a chat is in it. The chat is made with its first
-- writer. A name the message lacks is kept as it was; a row is written again
-- only when something of it changed, or an hour after they last wrote, so a
-- busy chat costs no write a message. Past max_people a chat takes no one new.
-- name: SeeChatPerson :exec
WITH made AS (
    INSERT INTO chats (team_id, channel_id, provider_ref)
    VALUES (sqlc.arg('team_id')::uuid, sqlc.arg('channel_id')::uuid, sqlc.arg('chat')::text)
    ON CONFLICT (channel_id, provider_ref) DO NOTHING
    RETURNING id
), chat AS (
    SELECT id FROM made
    UNION ALL
    SELECT id FROM chats
    WHERE channel_id = sqlc.arg('channel_id')::uuid AND provider_ref = sqlc.arg('chat')::text
)
INSERT INTO chat_people AS p (chat_id, sender_ref, name, is_bot, wrote_at)
SELECT chat.id, sqlc.arg('sender_ref')::text, sqlc.arg('name')::text, sqlc.arg('is_bot')::bool, now()
FROM chat
WHERE EXISTS (SELECT 1 FROM chat_people h WHERE h.chat_id = chat.id AND h.sender_ref = sqlc.arg('sender_ref')::text)
   OR (SELECT count(*) FROM chat_people h WHERE h.chat_id = chat.id) < sqlc.arg('max_people')::integer
ON CONFLICT (chat_id, sender_ref) DO UPDATE
SET name = coalesce(nullif(excluded.name, ''), p.name), wrote_at = excluded.wrote_at, left_at = NULL, gone = false
WHERE p.left_at IS NOT NULL OR p.wrote_at IS NULL OR p.wrote_at < now() - interval '1 hour'
   OR (excluded.name <> '' AND excluded.name <> p.name);

-- Who is in a chat now and has a name to be called by: the one they go by
-- there, else, where that is no name (name_of), their account's. The
-- channel's own bots are left out, as their agents are
-- named instead. Those let in come first, as anyone may choose what a
-- stranger is called, then those something is known of, then by name, which
-- does not change with who spoke last. total is how many there are, past
-- max_rows too.
-- name: ChatPeople :many
SELECT p.id, cs.user_id, p.sender_ref, p.mention_ref, shown.name, coalesce(account_name(u.name, u.issuer, u.subject), '')::text AS account_name, p.title, p.is_bot,
       (p.wrote_at IS NOT NULL)::bool AS wrote, (cs.user_id IS NOT NULL)::bool AS let_in,
       (count(*) OVER ())::bigint AS total
FROM chats c
JOIN chat_people p ON p.chat_id = c.id
LEFT JOIN channel_senders cs ON cs.channel_id = c.channel_id AND cs.sender_ref = p.sender_ref
LEFT JOIN users u ON u.id = cs.user_id
CROSS JOIN LATERAL (SELECT chat_name(p.name, p.sender_ref, u.name, u.issuer, u.subject)::text AS name) shown
WHERE c.channel_id = sqlc.arg('channel_id')::uuid AND c.provider_ref = sqlc.arg('chat')::text
  AND p.left_at IS NULL AND shown.name <> ''
  AND NOT EXISTS (SELECT 1 FROM bots b WHERE b.channel_id = c.channel_id
                                         AND lower(b.bot_ref) IN (lower(p.sender_ref), lower(p.mention_ref)))
ORDER BY (cs.user_id IS NOT NULL) DESC, (p.title <> '' OR EXISTS (
             SELECT 1 FROM memories m WHERE m.person_id = p.id AND m.status = 'active'
               AND (m.valid_until IS NULL OR m.valid_until >= (now() AT TIME ZONE 'UTC')::date)
               AND NOT EXISTS (SELECT 1 FROM team_settings ts WHERE ts.team_id = c.team_id AND NOT ts.memory))) DESC, lower(shown.name), p.sender_ref
LIMIT sqlc.arg('max_rows');

-- What agents learned of some of those in chats, newest first; nothing in a
-- team with memory off. own is what they said, or wrote, of themselves.
-- name: KnownOfPeople :many
SELECT p.id AS person_id, m.text, m.said_of_self AS own
FROM memories m
JOIN chat_people p ON p.id = m.person_id
JOIN chats c ON c.id = p.chat_id
WHERE m.person_id = ANY(sqlc.arg('people')::uuid[]) AND m.status = 'active'
  AND (m.valid_until IS NULL OR m.valid_until >= (now() AT TIME ZONE 'UTC')::date)
  AND NOT EXISTS (SELECT 1 FROM team_settings ts WHERE ts.team_id = c.team_id AND NOT ts.memory)
ORDER BY m.created_at DESC, m.id DESC;

-- Who accounts are, as the list of a chat names them: a bot of the channel
-- (bot_id) by its agent, anyone else by the name they go by there, else their account's.
-- '' is one nobody knows.
-- name: NamesInChat :many
SELECT r.ref::text AS ref, b.id AS bot_id, coalesce(a.name, '')::text AS agent, chat_name(p.name, r.ref, u.name, u.issuer, u.subject)::text AS name
FROM unnest(sqlc.arg('refs')::text[]) AS r(ref)
LEFT JOIN bots b ON b.channel_id = sqlc.arg('channel_id')::uuid AND b.bot_ref = r.ref
LEFT JOIN agents a ON a.id = b.agent_id
LEFT JOIN chats c ON c.channel_id = sqlc.arg('channel_id')::uuid AND c.provider_ref = sqlc.arg('chat')::text
LEFT JOIN chat_people p ON p.chat_id = c.id AND p.sender_ref = r.ref
LEFT JOIN channel_senders cs ON cs.channel_id = sqlc.arg('channel_id')::uuid AND cs.sender_ref = r.ref
LEFT JOIN users u ON u.id = cs.user_id;

-- What tells a person of an agent's name from the agent: the names of the
-- team's agents, and the accounts of the channel's own bots.
-- name: AgentsAndBots :one
SELECT ARRAY(SELECT name FROM agents WHERE team_id = sqlc.arg('team_id')::uuid)::text[] AS agents,
       ARRAY(SELECT bot_ref FROM bots WHERE channel_id = sqlc.arg('channel_id')::uuid AND bot_ref IS NOT NULL)::text[] AS bots;

-- Whether a chat's last read listed everyone in it. No row: a chat nobody
-- wrote in and nobody read.
-- name: ChatReadAll :one
SELECT read_all FROM chats
WHERE channel_id = sqlc.arg('channel_id')::uuid AND provider_ref = sqlc.arg('chat')::text;

-- An agent works in a chat: have its people read, unless they were lately or
-- are about to be.
-- name: WantChatRead :exec
INSERT INTO chats (team_id, channel_id, provider_ref, bot_id, wanted)
VALUES (sqlc.arg('team_id')::uuid, sqlc.arg('channel_id')::uuid, sqlc.arg('chat')::text, sqlc.narg('bot_id')::uuid, true)
ON CONFLICT (channel_id, provider_ref) DO UPDATE SET wanted = true, bot_id = excluded.bot_id
WHERE NOT chats.wanted AND chats.next_read <= now();

-- The next chat to read, taken by one reader for ten minutes. skip is the
-- channels this pass read already: one chat of an account at a time keeps
-- within its platform's rate. channels, when given, are the only ones read.
-- Its name is asked too (name_due) once a day, however many passes naming its
-- people takes.
-- name: ClaimChatRead :one
UPDATE chats SET next_read = now() + interval '10 minutes'
FROM channels ch
WHERE ch.id = chats.channel_id AND chats.id = (
    SELECT c.id FROM chats c
    JOIN channels k ON k.id = c.channel_id
    JOIN teams t ON t.id = c.team_id AND t.deleted_at IS NULL
    WHERE c.wanted AND c.next_read <= now()
      AND k.provider = ANY(sqlc.arg('providers')::text[])
      AND c.channel_id <> ALL(coalesce(sqlc.arg('skip')::uuid[], '{}'))
      AND (sqlc.arg('channels')::uuid[] IS NULL OR c.channel_id = ANY(sqlc.arg('channels')::uuid[]))
    ORDER BY c.next_read, c.id
    LIMIT 1
    FOR UPDATE OF c SKIP LOCKED)
RETURNING chats.id, chats.team_id, chats.channel_id, chats.provider_ref, chats.bot_id, ch.provider,
          (chats.name_read_at IS NULL OR chats.name_read_at < now() - interval '12 hours')::bool AS name_due;

-- Those a platform listed are in the chat, and, when it listed everyone, the
-- rest have left. named is one the list said who they are; what a list does
-- not say is kept. An account no longer in use stays gone, listed or not.
-- name: SaveChatMembers :exec
WITH given AS (
    SELECT unnest(sqlc.arg('refs')::text[]) AS ref, unnest(sqlc.arg('mention_refs')::text[]) AS mention_ref,
           unnest(sqlc.arg('names')::text[]) AS name, unnest(sqlc.arg('titles')::text[]) AS title,
           unnest(sqlc.arg('bots')::bool[]) AS is_bot, unnest(sqlc.arg('named')::bool[]) AS named
), gone AS (
    UPDATE chat_people SET left_at = now()
    WHERE chat_id = sqlc.arg('chat_id')::uuid AND sqlc.arg('everyone')::bool AND left_at IS NULL
      AND sender_ref <> ALL(sqlc.arg('refs')::text[])
)
INSERT INTO chat_people AS p (chat_id, sender_ref, mention_ref, name, title, is_bot, named_at)
SELECT sqlc.arg('chat_id')::uuid, g.ref, nullif(g.mention_ref, ''), g.name, g.title, g.is_bot,
       CASE WHEN g.named THEN now() END
FROM given g
ON CONFLICT (chat_id, sender_ref) DO UPDATE
SET mention_ref = coalesce(excluded.mention_ref, p.mention_ref),
    name = coalesce(nullif(excluded.name, ''), p.name),
    title = CASE WHEN excluded.named_at IS NULL THEN p.title ELSE excluded.title END,
    is_bot = CASE WHEN excluded.named_at IS NULL THEN p.is_bot ELSE excluded.is_bot END,
    named_at = coalesce(excluded.named_at, p.named_at),
    left_at = CASE WHEN p.gone THEN p.left_at END;

-- Those in a chat the platform has yet to say who they are, or said over a
-- week ago: never asked first. One it would not say of is left for a day.
-- name: ChatPeopleToName :many
SELECT sender_ref FROM chat_people
WHERE chat_id = sqlc.arg('chat_id')::uuid AND left_at IS NULL
  AND (named_at IS NULL OR named_at < now() - interval '7 days')
  AND (unnamed_at IS NULL OR unnamed_at < now() - interval '1 day')
ORDER BY named_at NULLS FIRST, sender_ref
LIMIT sqlc.arg('max_rows');

-- Who one of them is, as the platform says. gone is an account no longer in
-- use.
-- name: NameChatPerson :exec
UPDATE chat_people
SET name = coalesce(nullif(sqlc.arg('name')::text, ''), name), title = sqlc.arg('title')::text,
    is_bot = sqlc.arg('is_bot')::bool, named_at = now(),
    gone = sqlc.arg('gone')::bool, unnamed_at = NULL,
    left_at = CASE WHEN sqlc.arg('gone')::bool THEN now() ELSE left_at END
WHERE chat_id = sqlc.arg('chat_id')::uuid AND sender_ref = sqlc.arg('sender_ref')::text;

-- The platform would not say who one of them is.
-- name: LeaveChatPersonUnnamed :exec
UPDATE chat_people SET unnamed_at = now()
WHERE chat_id = sqlc.arg('chat_id')::uuid AND sender_ref = sqlc.arg('sender_ref')::text;

-- A read that ended: when the chat may be read again, and whether that is
-- wanted already, as one with people still to name is. everyone is null for
-- a read that listed nobody, name for one that did not learn what the chat is
-- called, and missing_scopes for one that failed for another reason: what was
-- known stays.
-- name: FinishChatRead :exec
UPDATE chats
SET wanted = sqlc.arg('wanted')::bool, next_read = now() + make_interval(secs => sqlc.arg('wait_seconds')::float8),
    read_at = CASE WHEN sqlc.narg('everyone')::bool IS NULL THEN read_at ELSE now() END,
    read_all = coalesce(sqlc.narg('everyone')::bool, read_all),
    name = coalesce(sqlc.narg('name')::text, name),
    name_read_at = CASE WHEN sqlc.narg('name')::text IS NULL THEN name_read_at ELSE now() END,
    missing_scopes = coalesce(sqlc.narg('missing_scopes')::text[], missing_scopes)
WHERE id = sqlc.arg('id')::uuid;

-- What an app may read is the same in every chat it is asked of, so what one
-- read of a bot's found it lacks is so of the others that were refused.
-- name: ScopesMissing :exec
UPDATE chats SET missing_scopes = sqlc.arg('missing_scopes')::text[]
WHERE id IN (SELECT c.id FROM chats c
             WHERE c.bot_id = sqlc.arg('bot_id')::uuid AND c.missing_scopes <> '{}' AND c.missing_scopes <> sqlc.arg('missing_scopes')::text[]
             ORDER BY c.id FOR UPDATE);

-- One chat a bot could read says only that its app has what that one takes, so
-- those that were refused are read again, each for itself: an hour after it was.
-- name: WantRefusedChats :exec
UPDATE chats SET wanted = true
WHERE id IN (SELECT c.id FROM chats c
             WHERE c.bot_id = sqlc.arg('bot_id')::uuid AND c.missing_scopes <> '{}' AND NOT c.wanted
             ORDER BY c.id FOR UPDATE);

-- Those in the team's chats, one row a chat they are in, by name: of all, or
-- of the one person someone in a chat is (same_person), or called one name in
-- any case. Only those with a name, and never the channel's own bots. first_id
-- is the same on every row of one account, to tell two people of one name apart
-- without saying what their account is: on WhatsApp it can be a phone number.
-- name: ListChatPeople :many
SELECT p.id, cs.user_id, shown.name, lower(shown.name)::text AS sort_name, p.title, p.is_bot, p.wrote_at, (p.left_at IS NOT NULL)::bool AS has_left,
       c.id AS chat_id, c.name AS chat, ch.id AS channel_id, ch.name AS channel, ch.provider,
       (SELECT f.id FROM chats k JOIN chat_people f ON f.chat_id = k.id
        WHERE k.channel_id = c.channel_id AND f.sender_ref = p.sender_ref
        ORDER BY f.created_at, f.id LIMIT 1)::uuid AS first_id
FROM chats c
JOIN channels ch ON ch.id = c.channel_id
JOIN chat_people p ON p.chat_id = c.id
LEFT JOIN channel_senders cs ON cs.channel_id = c.channel_id AND cs.sender_ref = p.sender_ref
LEFT JOIN users u ON u.id = cs.user_id
CROSS JOIN LATERAL (SELECT chat_name(p.name, p.sender_ref, u.name, u.issuer, u.subject)::text AS name) shown
-- The channel's team is its chats', and has the index.
WHERE ch.team_id = sqlc.arg('team_id')::uuid AND c.team_id = ch.team_id AND shown.name <> ''
  AND NOT EXISTS (SELECT 1 FROM bots b WHERE b.channel_id = c.channel_id
                                         AND lower(b.bot_ref) IN (lower(p.sender_ref), lower(p.mention_ref)))
  AND (sqlc.narg('person_id')::uuid IS NULL OR (c.channel_id, p.sender_ref) IN (
       SELECT s.channel_id, s.sender_ref FROM same_person s WHERE s.person_id = sqlc.narg('person_id')::uuid AND s.team_id = sqlc.arg('team_id')::uuid))
  -- The name shown is one of the two, and working out which is the slow part.
  AND (sqlc.arg('q')::text = '' OR strpos(lower(p.name), lower(sqlc.arg('q')::text)) > 0
       OR strpos(lower(u.name), lower(sqlc.arg('q')::text)) > 0)
  AND (sqlc.arg('q')::text = '' OR strpos(lower(shown.name), lower(sqlc.arg('q')::text)) > 0)
  AND (sqlc.arg('called')::text = '' OR lower(sqlc.arg('called')::text) IN (lower(p.name), lower(u.name)))
  AND (sqlc.arg('called')::text = '' OR lower(shown.name) = lower(sqlc.arg('called')::text))
  AND (NOT sqlc.arg('use_cursor')::bool
       OR (lower(shown.name), p.id) > (sqlc.arg('after_name')::text, sqlc.arg('after_id')::uuid))
ORDER BY lower(shown.name), p.id
LIMIT sqlc.arg('page_size');

-- People who left a chat 90 days ago.
-- name: ForgetLeftPeople :execrows
DELETE FROM chat_people WHERE left_at < now() - interval '90 days';

-- Asks nothing can answer any more: an answer comes within a day of one, and
-- its message may be delivered again for a while after.
-- name: ForgetAsks :execrows
DELETE FROM asked_people WHERE asked_at < now() - interval '7 days';

-- A person an agent asked in a thread, through its bot, by one of its replies:
-- asked again, they may answer again.
-- name: AskPerson :exec
INSERT INTO asked_people (session_id, bot_id, sender_ref, run_id, event_seq)
VALUES (sqlc.arg('session_id')::uuid, sqlc.arg('bot_id')::uuid, sqlc.arg('sender_ref')::text,
        sqlc.arg('run_id')::uuid, sqlc.arg('event_seq')::integer)
ON CONFLICT DO NOTHING;

-- The first message someone asked writes in the thread after it, within a
-- day, spends it, and any ask before it, whatever it says; the same message
-- delivered again finds them spent by itself. One from someone not let in yet spends nothing,
-- as it is not read. A question none of which reached the chat, not
-- yet or not ever, asked nobody.
-- name: SpendAsk :execrows
UPDATE asked_people a
SET answered_by = CASE WHEN EXISTS (
        SELECT 1 FROM channel_senders cs WHERE cs.channel_id = s.channel_id AND cs.sender_ref = a.sender_ref)
    THEN sqlc.arg('message')::text END
FROM sessions s
WHERE s.id = a.session_id AND s.channel_id = sqlc.arg('channel_id')::uuid
  AND s.provider_ref = sqlc.arg('conversation')::text
  AND a.bot_id = sqlc.arg('bot_id')::uuid AND a.sender_ref = sqlc.arg('sender_ref')::text
  AND (a.answered_by IS NULL OR a.answered_by = sqlc.arg('message')::text)
  AND sqlc.arg('sent_at')::timestamptz > a.asked_at
  AND sqlc.arg('sent_at')::timestamptz < a.asked_at + interval '1 day'
  AND EXISTS (SELECT 1 FROM replies r WHERE r.run_id = a.run_id AND r.event_seq = a.event_seq
                AND (r.status = 'sent' OR r.parts_sent > 0));
