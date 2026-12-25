-- Where a schedule or a watcher may answer, besides its own conversation.
-- See internal/triggers.

-- Conversations a person talked in lately, on a chat rather than the
-- dashboard, newest first: a schedule may answer there. Never another
-- schedule's or watcher's own. A conversation's last message bounds the scan,
-- and each one's newest message of theirs is read by its index.
-- name: ListTargetChats :many
SELECT ss.id, ss.channel_id::uuid AS channel_id, ch.name AS channel_name, ch.provider,
       ss.kind, ss.provider_ref::text AS provider_ref, ss.user_id,
       last.received_at::timestamptz AS last_said, left(last.text, 200)::text AS last_text
FROM sessions ss
JOIN channels ch ON ch.id = ss.channel_id
CROSS JOIN LATERAL (
    SELECT m.received_at, m.text
    FROM messages m
    WHERE m.session_id = ss.id AND m.user_id = sqlc.arg('user_id')::uuid AND NOT m.answer
      AND m.received_at > sqlc.arg('since')::timestamptz
    ORDER BY m.received_at DESC
    LIMIT 1
) last
WHERE ss.team_id = sqlc.arg('team_id') AND ss.status = 'open'
  AND ss.last_message_at > sqlc.arg('since')::timestamptz
  AND ss.schedule_id IS NULL AND ss.watcher_id IS NULL AND ch.provider <> 'dashboard'
  AND (sqlc.narg('session_id')::uuid IS NULL OR ss.id = sqlc.narg('session_id')::uuid)
ORDER BY last_said DESC, ss.id
LIMIT sqlc.arg('page_size');

-- Group chats the bot is in, as their conversations show, on the platforms
-- that list no channels of their own: a schedule may post at their top level.
-- A platform whose groups have no threads (Telegram, WhatsApp) names a
-- group's top level by the group's own conversation.
-- name: ListTargetGroups :many
SELECT ss.id, ss.channel_id::uuid AS channel_id, ch.name AS channel_name, ch.provider,
       ss.provider_ref::text AS provider_ref, ss.last_message_at
FROM sessions ss
JOIN channels ch ON ch.id = ss.channel_id
WHERE ss.team_id = sqlc.arg('team_id') AND ss.status = 'open' AND ss.kind = 'group'
  AND ss.schedule_id IS NULL AND ss.watcher_id IS NULL AND ch.provider <> 'dashboard'
  AND ch.provider <> ALL(coalesce(sqlc.arg('listers')::text[], '{}'))
  AND (sqlc.narg('session_id')::uuid IS NULL OR ss.id = sqlc.narg('session_id')::uuid)
ORDER BY ss.last_message_at DESC, ss.id
LIMIT sqlc.arg('page_size');

-- Channels a person is let in on, one row each with the platform's id for
-- them (their newest link on it): where a schedule may open their direct
-- conversation.
-- name: ListSenderChannels :many
SELECT DISTINCT ON (c.id) c.id, c.name, c.provider, cs.sender_ref
FROM channel_senders cs
JOIN channels c ON c.id = cs.channel_id
WHERE c.team_id = sqlc.arg('team_id') AND cs.user_id = sqlc.arg('user_id')::uuid
  AND (sqlc.narg('channel_id')::uuid IS NULL OR c.id = sqlc.narg('channel_id')::uuid)
ORDER BY c.id, cs.created_at DESC;

-- A team's channels on the named providers: those a channel id can be looked
-- up on.
-- name: ListChannelsOn :many
SELECT id, name, provider FROM channels
WHERE team_id = sqlc.arg('team_id') AND provider = ANY(sqlc.arg('providers')::text[])
  AND (sqlc.narg('channel_id')::uuid IS NULL OR id = sqlc.narg('channel_id')::uuid)
ORDER BY name, id;

-- The bot an agent answers through on each of its team's channels, NULL on
-- one where it has none. A channel with no bots at all (a custom one, whose
-- receiver is told the agent's name) has no row: any agent answers there.
-- name: ListAgentVoices :many
SELECT c.id AS channel_id, b.id AS bot_id
FROM channels c
LEFT JOIN bots b ON b.channel_id = c.id AND b.agent_id = sqlc.arg('agent_id')::uuid
WHERE c.team_id = sqlc.arg('team_id')::uuid
  AND (sqlc.narg('channel_id')::uuid IS NULL OR c.id = sqlc.narg('channel_id')::uuid)
  AND EXISTS (SELECT 1 FROM bots x WHERE x.channel_id = c.id);

-- Of these conversations, those an agent's bot is known to be in: one a
-- message came through it in, or a schedule's own that was checked to be a
-- place of its (session_bots). One with no bot on record is from before they
-- were kept, when a channel had only its own, the bot with the channel's id.
-- name: ListSessionsWithAgent :many
SELECT ss.id
FROM sessions ss
JOIN bots b ON b.channel_id = ss.channel_id AND b.agent_id = sqlc.arg('agent_id')::uuid
WHERE ss.id = ANY (sqlc.arg('session_ids')::uuid[]) AND ss.team_id = sqlc.arg('team_id')::uuid
  AND (EXISTS (SELECT 1 FROM session_bots sb WHERE sb.session_id = ss.id AND sb.bot_id = b.id)
    OR (b.id = ss.channel_id AND NOT EXISTS (SELECT 1 FROM session_bots sb WHERE sb.session_id = ss.id)));

-- The bots known to be in a place, whose conversations these are together:
-- of_hub is the one of the team's hub agent. No row is a place none is on
-- record in (see ListSessionsWithAgent).
-- name: ListPlaceBots :many
SELECT DISTINCT b.id, coalesce(b.agent_id = ts.hub_agent_id, false)::bool AS of_hub
FROM session_bots sb
JOIN sessions ss ON ss.id = sb.session_id
JOIN bots b ON b.id = sb.bot_id AND b.channel_id = ss.channel_id
LEFT JOIN team_settings ts ON ts.team_id = ss.team_id
WHERE sb.session_id = ANY (sqlc.arg('session_ids')::uuid[]) AND ss.team_id = sqlc.arg('team_id')::uuid
ORDER BY b.id;

-- Where a schedule or a watcher answers: its own conversation, which keeps
-- the place's channel and ref, and the chat open there now, or its own when
-- none is.
-- name: GetTriggerPlace :one
SELECT ss.id AS own, ss.channel_id::uuid AS channel_id, ss.kind, ss.provider_ref::text AS provider_ref,
       ch.name AS channel_name, ch.provider, coalesce(trigger_chat(ss.id, sqlc.arg('target')::text), ss.id)::uuid AS chat
FROM sessions ss
JOIN channels ch ON ch.id = ss.channel_id
WHERE ss.team_id = sqlc.arg('team_id')::uuid
  AND (ss.schedule_id = sqlc.arg('trigger_id')::uuid OR ss.watcher_id = sqlc.arg('trigger_id')::uuid);
