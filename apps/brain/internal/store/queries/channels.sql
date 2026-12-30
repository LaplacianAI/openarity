-- name: CreateChannel :one
INSERT INTO channels (team_id, provider, name, reply_url, notify_strangers, default_agent_id, account_ref)
VALUES (sqlc.arg('team_id'), sqlc.arg('provider'), sqlc.arg('name'), sqlc.narg('reply_url'),
        COALESCE(sqlc.narg('notify_strangers')::bool, true), sqlc.narg('default_agent_id'),
        sqlc.narg('account_ref'))
RETURNING *;

-- A channel's bot, made with it and with its id, so the hook URL and the
-- secret path, which carry the channel's id, name the bot too.
-- name: CreateBot :one
INSERT INTO bots (id, team_id, channel_id, agent_id, name, bot_ref, answers_in, trigger_word)
VALUES (sqlc.arg('id'), sqlc.arg('team_id'), sqlc.arg('channel_id'), sqlc.narg('agent_id'), sqlc.arg('name'),
        sqlc.narg('bot_ref'),
        COALESCE(sqlc.narg('answers_in')::text, 'everywhere'),
        NULLIF(sqlc.narg('trigger_word')::text, ''))
RETURNING *;

-- Each field changes only when it was sent. A null reply_url stops replies
-- from being sent; the ones already waiting fail.
-- name: UpdateChannel :one
UPDATE channels
SET name = COALESCE(sqlc.narg('name')::text, name),
    reply_url = CASE WHEN sqlc.arg('set_reply_url')::bool THEN sqlc.narg('reply_url') ELSE reply_url END,
    notify_strangers = COALESCE(sqlc.narg('notify_strangers')::bool, notify_strangers),
    reply_mode = COALESCE(sqlc.narg('reply_mode')::text, reply_mode),
    default_agent_id = COALESCE(sqlc.narg('default_agent_id')::uuid, default_agent_id),
    fast_model = CASE WHEN sqlc.arg('set_fast_model')::bool THEN sqlc.narg('fast_model') ELSE fast_model END,
    updated_at = now()
WHERE id = sqlc.arg('id') AND team_id = sqlc.arg('team_id')
RETURNING *;

-- Each field changes only when it was sent; an empty trigger_word takes the
-- word away.
-- name: UpdateBot :one
UPDATE bots b
SET answers_in = n.answers_in,
    trigger_word = n.trigger_word,
    agent_id = n.agent_id,
    name = n.name,
    bot_ref = n.bot_ref,
    -- Moved only by a change: a PATCH that sends what is there changes
    -- nothing.
    updated_at = CASE WHEN (n.answers_in, n.trigger_word, n.agent_id, n.name, n.bot_ref)
                           IS DISTINCT FROM (b.answers_in, b.trigger_word, b.agent_id, b.name, b.bot_ref)
                      THEN now() ELSE b.updated_at END
FROM (SELECT o.id,
             COALESCE(sqlc.narg('answers_in')::text, o.answers_in) AS answers_in,
             COALESCE(sqlc.narg('agent_id')::uuid, o.agent_id) AS agent_id,
             COALESCE(sqlc.narg('name')::text, o.name) AS name,
             COALESCE(sqlc.narg('bot_ref')::text, o.bot_ref) AS bot_ref,
             CASE WHEN sqlc.narg('trigger_word')::text IS NULL THEN o.trigger_word
                  ELSE NULLIF(sqlc.narg('trigger_word')::text, '') END AS trigger_word
      FROM bots o WHERE o.id = sqlc.arg('id') AND o.team_id = sqlc.arg('team_id')
      -- Locked as it is read: a PATCH waiting on another reads what that one
      -- wrote, so a field it leaves alone is not put back as it was.
      FOR UPDATE) n
WHERE b.id = n.id
RETURNING b.*;

-- name: GetBot :one
SELECT * FROM bots WHERE id = $1;

-- name: GetChannel :one
-- A deleted team's channel answers as an unknown one, so its webhooks are
-- refused before the gateway fetches any attachment.
SELECT c.*
FROM channels c
JOIN teams t ON t.id = c.team_id
WHERE c.id = $1 AND t.deleted_at IS NULL;

-- name: DeleteChannel :exec
DELETE FROM channels WHERE id = $1;

-- LockChannel holds a channel being deleted, so no sender is bound to it
-- between reading its users and its delete: a bind shares it first.
-- name: LockChannel :exec
SELECT id FROM channels WHERE id = $1 FOR UPDATE;

-- LockChannelForBots holds a channel while one of its bots is added or
-- changed: against another such change and the channel's delete, but not
-- against a delivery's or a bind's FOR KEY SHARE (ShareChannel), so a slow
-- secret store never holds up the channel's messages.
-- name: LockChannelForBots :exec
SELECT id FROM channels WHERE id = $1 FOR NO KEY UPDATE;

-- ShareChannel is the first lock a sender's bind takes, the channel's, and
-- its team, whose lock the bind takes next (the order in store/members.go).
-- name: ShareChannel :one
SELECT team_id FROM channels WHERE id = $1 FOR KEY SHARE;

-- ListChannelUsersOf is the channel users a channel's senders speak as,
-- whom deleting it, and its senders with it, may leave speaking as nobody.
-- name: ListChannelUsersOf :many
SELECT DISTINCT cs.user_id FROM channel_senders cs
JOIN users u ON u.id = cs.user_id
WHERE cs.channel_id = $1 AND u.issuer = 'openarity:channel'
ORDER BY cs.user_id;

-- Each channel with when it was last used and how many of its sessions were
-- active in the last day, by the session rule: a member who cannot open a
-- direct session is not told when it last moved. last_message_at comes
-- through a LEFT JOIN on the newest session's id, so a quiet channel reads
-- as NULL; sessions_channel_recent_idx serves both reads.
-- name: ListChannelsByTeam :many
SELECT sqlc.embed(c),
    b.id AS bot_id, b.agent_id AS bot_agent_id, b.answers_in AS bot_answers_in, b.trigger_word AS bot_trigger_word,
    (SELECT count(*) FROM bots cb WHERE cb.channel_id = c.id) AS bot_count,
    -- The agents of its first three bots, oldest first, for a list row.
    ARRAY(SELECT a.name FROM bots cb JOIN agents a ON a.id = cb.agent_id
          WHERE cb.channel_id = c.id ORDER BY cb.created_at, cb.id LIMIT 3)::text[] AS bot_agents,
    latest.last_message_at,
    (SELECT count(*) FROM sessions s
     WHERE s.channel_id = c.id
       AND s.last_message_at >= now() - interval '24 hours'
       AND (s.kind <> 'direct'
        OR sqlc.arg('moderator')::bool
        OR s.user_id = sqlc.arg('viewer')::uuid)) AS sessions_24h
FROM channels c
LEFT JOIN bots b ON b.id = c.id
LEFT JOIN sessions latest ON latest.id = (
    SELECT s.id FROM sessions s
    WHERE s.channel_id = c.id
      AND (s.kind <> 'direct'
       OR sqlc.arg('moderator')::bool
       OR s.user_id = sqlc.arg('viewer')::uuid)
    ORDER BY s.last_message_at DESC, s.id DESC
    LIMIT 1
)
WHERE c.team_id = sqlc.arg('team_id')
  AND (NOT sqlc.arg('use_cursor')::bool
   OR (c.created_at, c.id) < (sqlc.arg('after_created_at')::timestamptz, sqlc.arg('after_id')::uuid))
ORDER BY c.created_at DESC, c.id DESC
LIMIT sqlc.arg('page_size');

-- Every bot on a channel of these providers in a team not deleted, for
-- pointing each at its own hook again when the brain starts.
-- name: ListLiveBotsOf :many
SELECT b.id, b.channel_id, b.team_id, c.provider FROM bots b
JOIN channels c ON c.id = b.channel_id
JOIN teams t ON t.id = c.team_id AND t.deleted_at IS NULL
WHERE c.provider = ANY(sqlc.arg('providers')::text[])
ORDER BY b.created_at, b.id;

-- What holds an agent, refusing its delete: the bots that speak for it, and
-- the channels whose default it is, whose bot is the empty string.
-- name: ListAgentHolders :many
SELECT b.name::text AS bot, c.name::text AS channel FROM bots b JOIN channels c ON c.id = b.channel_id
WHERE b.agent_id = sqlc.arg('agent_id')::uuid
UNION ALL
SELECT ''::text, c.name::text FROM channels c WHERE c.default_agent_id = sqlc.arg('agent_id')::uuid
ORDER BY channel, bot;

-- A bot added to a channel, with an id of its own: its hook URL and secret
-- path carry that id.
-- name: CreateAddedBot :one
INSERT INTO bots (team_id, channel_id, agent_id, name, bot_ref, answers_in, trigger_word)
VALUES (sqlc.arg('team_id'), sqlc.arg('channel_id'), sqlc.arg('agent_id'), sqlc.arg('name'),
        sqlc.narg('bot_ref'), COALESCE(sqlc.narg('answers_in')::text, 'everywhere'),
        NULLIF(sqlc.narg('trigger_word')::text, ''))
RETURNING *;

-- A channel's bots, oldest first (its first bot, the one with its id, is
-- the oldest), each with its agent's name and the scopes its app lacks to say
-- who is in the chats it was asked of.
-- name: ListChannelBots :many
SELECT sqlc.embed(b), a.name AS agent_name,
       ARRAY(SELECT DISTINCT s.scope FROM chats c, unnest(c.missing_scopes) AS s(scope)
             WHERE c.bot_id = b.id AND c.channel_id = b.channel_id ORDER BY s.scope)::text[] AS missing_scopes
FROM bots b
JOIN agents a ON a.id = b.agent_id
WHERE b.channel_id = sqlc.arg('channel_id') AND b.team_id = sqlc.arg('team_id')
  AND (NOT sqlc.arg('use_cursor')::bool
   OR (b.created_at, b.id) > (sqlc.arg('after_created_at')::timestamptz, sqlc.arg('after_id')::uuid))
ORDER BY b.created_at, b.id
LIMIT sqlc.arg('page_size');

-- name: GetChannelBot :one
SELECT sqlc.embed(b), a.name AS agent_name
FROM bots b
JOIN agents a ON a.id = b.agent_id
WHERE b.id = sqlc.arg('id') AND b.channel_id = sqlc.arg('channel_id') AND b.team_id = sqlc.arg('team_id');

-- Every other bot of a channel, whose words a new or changed word must
-- stay clear of.
-- name: ListSiblingBots :many
SELECT * FROM bots
WHERE channel_id = sqlc.arg('channel_id') AND id <> sqlc.arg('except')::uuid
ORDER BY created_at, id;

-- A bot removed; never the channel's first, which carries its id.
-- name: DeleteAddedBot :execrows
DELETE FROM bots
WHERE id = sqlc.arg('id') AND channel_id = sqlc.arg('channel_id') AND team_id = sqlc.arg('team_id')
  AND id <> channel_id;

-- The account a channel is in, set by the first bot that names one.
-- name: SetChannelAccount :exec
UPDATE channels SET account_ref = sqlc.arg('account_ref')::text, updated_at = now()
WHERE id = sqlc.arg('id') AND account_ref IS NULL;

-- The ids of a channel's bots, for letting each go when the channel does.
-- name: ListChannelBotIDs :many
SELECT id FROM bots WHERE channel_id = $1 ORDER BY created_at, id;

-- Bots on a channel of these providers in a team not deleted whose own
-- user is not known yet, for asking once at start.
-- name: ListBotsToIdentify :many
SELECT b.id, b.channel_id, b.team_id, c.provider, c.account_ref FROM bots b
JOIN channels c ON c.id = b.channel_id
JOIN teams t ON t.id = c.team_id AND t.deleted_at IS NULL
WHERE c.provider = ANY(sqlc.arg('providers')::text[]) AND b.bot_ref IS NULL
ORDER BY b.created_at, b.id;

-- A bot's own user, kept when no other bot on its platform, in a team not
-- deleted, is that user already: 0 rows when it is (or the bot has one).
-- Under LockBotRef.
-- name: SetBotRef :execrows
UPDATE bots b SET bot_ref = sqlc.arg('bot_ref')::text
WHERE b.id = sqlc.arg('id') AND b.bot_ref IS NULL
  AND NOT EXISTS (SELECT 1 FROM bots o JOIN channels oc ON oc.id = o.channel_id
                  JOIN teams ot ON ot.id = oc.team_id AND ot.deleted_at IS NULL
                  WHERE o.bot_ref = sqlc.arg('bot_ref')::text AND o.id <> b.id
                    AND oc.provider = (SELECT c.provider FROM channels c WHERE c.id = b.channel_id));

-- Held for the rest of the transaction by whoever writes a bot's own user,
-- so two writers of one user on one platform take turns: a Telegram bot or
-- a Slack app has one webhook, so it is one bot, in whichever team.
-- name: LockBotRef :exec
SELECT pg_advisory_xact_lock(hashtextextended('bot_ref:' || sqlc.arg('provider')::text || ':' || sqlc.arg('bot_ref')::text, 0));

-- Whether another bot on the platform is this user already. A deleted
-- team's bots are not: its webhooks are refused, and its channels wait only
-- for the purge.
-- name: BotRefTaken :one
SELECT EXISTS (
    SELECT 1 FROM bots b JOIN channels c ON c.id = b.channel_id
    JOIN teams t ON t.id = c.team_id AND t.deleted_at IS NULL
    WHERE c.provider = sqlc.arg('provider')::text AND b.bot_ref = sqlc.arg('bot_ref')::text
      AND b.id <> sqlc.arg('except')::uuid
)::bool AS taken;

-- The bots of a team that are a platform user, by platform and user, in
-- the order RestoreTeam takes their locks (LockBotRef), so two restores
-- never wait on each other in turn; every other holder takes one user's.
-- name: ListTeamBotRefs :many
SELECT b.id, c.provider, b.bot_ref::text AS bot_ref FROM bots b
JOIN channels c ON c.id = b.channel_id
WHERE b.team_id = $1 AND b.bot_ref IS NOT NULL
ORDER BY c.provider, b.bot_ref;

-- Whether the agent has a bot in the channel already.
-- name: AgentHasBotHere :one
SELECT EXISTS (
    SELECT 1 FROM bots WHERE channel_id = sqlc.arg('channel_id')::uuid AND agent_id = sqlc.arg('agent_id')::uuid
)::bool AS has;
