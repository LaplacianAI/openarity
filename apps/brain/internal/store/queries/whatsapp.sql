-- Every live team's WhatsApp channel has an account row, so a role can
-- lease it. A channel deleted takes its row with it.
-- name: EnsureWhatsAppAccounts :exec
INSERT INTO whatsapp_accounts (channel_id)
SELECT c.id FROM channels c
JOIN teams t ON t.id = c.team_id AND t.deleted_at IS NULL
WHERE c.provider = 'whatsapp'
ON CONFLICT (channel_id) DO NOTHING;

-- A role takes the accounts nobody holds, or whose holder stopped renewing,
-- and renews its own. Two roles at once each wait on the row's lock, and the
-- second finds it fresh and held. A deleted team's are not taken: its
-- channels take no messages, nor one without its bot, a fault that
-- WhatsAppAccountsWithoutBot reports.
-- name: LeaseWhatsAppAccounts :many
UPDATE whatsapp_accounts a
SET held_by = sqlc.arg('holder')::text, heartbeat_at = now()
FROM channels c
JOIN teams t ON t.id = c.team_id AND t.deleted_at IS NULL
JOIN bots b ON b.id = c.id
WHERE a.channel_id = c.id
  AND (a.held_by = sqlc.arg('holder')::text OR a.held_by IS NULL
       OR a.heartbeat_at < now() - make_interval(secs => sqlc.arg('stale_seconds')::float8))
RETURNING a.channel_id, c.team_id, c.notify_strangers, b.id AS bot_id, b.answers_in, b.trigger_word, b.agent_id,
          a.state, a.jid, a.pair_seq, a.pair_seen, a.pair_method, a.pair_phone,
          -- The channel's other bots on its one device, oldest first: a
          -- message goes to each whose word it holds, or the wordless one.
          coalesce((SELECT jsonb_agg(jsonb_build_object('id', ob.id, 'agent_id', ob.agent_id,
                                                        'answers_in', ob.answers_in, 'trigger_word', ob.trigger_word)
                                     ORDER BY ob.created_at, ob.id)
                    FROM bots ob WHERE ob.channel_id = c.id AND ob.id <> c.id), '[]')::jsonb AS other_bots,
          -- The words of every bot of the other channels linked to this
          -- number, '' for one with none: every message reaches each, so the
          -- words decide which.
          ARRAY(SELECT coalesce(ob.trigger_word, '')
                FROM whatsapp_accounts o JOIN bots ob ON ob.channel_id = o.channel_id
                WHERE o.phone = a.phone AND o.channel_id <> a.channel_id)::text[] AS shared_words;

-- The live team's numbers the lease passes over because their channel has
-- no bot: never so but by a fault, which the role logs rather than leave a
-- number unconnected with nothing said.
-- name: WhatsAppAccountsWithoutBot :many
SELECT a.channel_id FROM whatsapp_accounts a
JOIN channels c ON c.id = a.channel_id
JOIN teams t ON t.id = c.team_id AND t.deleted_at IS NULL
WHERE NOT EXISTS (SELECT 1 FROM bots b WHERE b.id = c.id)
ORDER BY a.channel_id;

-- A role stopping lets its accounts go, so another takes them at once.
-- name: ReleaseWhatsAppAccounts :exec
UPDATE whatsapp_accounts SET held_by = NULL, heartbeat_at = NULL
WHERE held_by = sqlc.arg('holder')::text;

-- What a pairing shows: the newest QR or code, or why it stopped. Only the
-- holder writes, so a role that lost the lease cannot overwrite another's.
-- name: SetWhatsAppPairing :execrows
UPDATE whatsapp_accounts
SET state = 'pairing', pair_seen = greatest(pair_seen, sqlc.arg('seq')::bigint),
    pair_qr = sqlc.narg('qr'), pair_code = sqlc.narg('code'), pair_error = NULL, updated_at = now()
WHERE channel_id = sqlc.arg('channel_id') AND held_by = sqlc.arg('holder')::text;

-- name: SetWhatsAppLinked :execrows
UPDATE whatsapp_accounts
SET state = 'connected', jid = sqlc.arg('jid'), phone = sqlc.arg('phone'),
    pair_method = NULL, pair_phone = NULL, pair_qr = NULL, pair_code = NULL, pair_error = NULL,
    updated_at = now()
WHERE channel_id = sqlc.arg('channel_id') AND held_by = sqlc.arg('holder')::text;

-- The device is no longer linked, or never was: why, for the person to read.
-- name: SetWhatsAppUnpaired :execrows
UPDATE whatsapp_accounts
SET state = 'unpaired', jid = NULL, phone = NULL,
    pair_method = NULL, pair_phone = NULL, pair_qr = NULL, pair_code = NULL,
    pair_error = sqlc.narg('error'), updated_at = now()
WHERE channel_id = sqlc.arg('channel_id') AND held_by = sqlc.arg('holder')::text;

-- Every device an account names, so one no account names can be let go.
-- name: ListWhatsAppJIDs :many
SELECT jid::text FROM whatsapp_accounts WHERE jid IS NOT NULL;

-- name: WhatsAppPartSent :one
SELECT message_id FROM whatsapp_sent WHERE channel_id = $1 AND part_id = $2;

-- name: RecordWhatsAppPart :exec
INSERT INTO whatsapp_sent (channel_id, part_id, message_id, poll) VALUES ($1, $2, $3, $4)
ON CONFLICT (channel_id, part_id) DO NOTHING;

-- The part a poll was sent as, from the message a vote names.
-- name: WhatsAppPollPart :one
SELECT part_id FROM whatsapp_sent WHERE channel_id = $1 AND message_id = $2 AND poll;

-- Whether any channel on this number sent the message: its echo, come back
-- through another channel's connection on a shared number, which never saw
-- the send. Kept a day, as a part is, longer than any echo takes.
-- name: WhatsAppSentOnNumber :one
SELECT EXISTS (
    SELECT 1 FROM whatsapp_sent s
    JOIN whatsapp_accounts a ON a.channel_id = s.channel_id
    WHERE s.message_id = sqlc.arg('message_id')::text
      AND split_part(split_part(a.jid, '@', 1), ':', 1) = sqlc.arg('number')::text
)::bool;

-- A part is kept a day, a poll 30: votes come long after a reply is sent.
-- name: PruneWhatsAppSent :exec
DELETE FROM whatsapp_sent
WHERE sent_at < now() - CASE WHEN poll THEN interval '30 days' ELSE interval '1 day' END;

-- Asking for a pairing: a new request (pair_seq moves on), and what showed
-- before cleared. The role holding the channel takes it at its next renewal.
-- The row is made here if no role has made it yet, so asking works before
-- any role runs.
-- name: RequestWhatsAppPairing :exec
INSERT INTO whatsapp_accounts (channel_id, state, pair_seq, pair_method, pair_phone)
VALUES (sqlc.arg('channel_id'), 'pairing', 1, sqlc.arg('method'), sqlc.narg('phone'))
ON CONFLICT (channel_id) DO UPDATE
SET state = 'pairing', pair_seq = whatsapp_accounts.pair_seq + 1,
    pair_method = EXCLUDED.pair_method, pair_phone = EXCLUDED.pair_phone,
    pair_qr = NULL, pair_code = NULL, pair_error = NULL, updated_at = now();

-- What a person sees of a channel's number: linked or not, the pairing's QR
-- or code, why it stopped, and whether any role holds the channel now.
-- name: GetWhatsAppAccount :one
SELECT state, phone, pair_method, pair_qr, pair_code, pair_error, updated_at,
       coalesce(heartbeat_at > now() - make_interval(secs => sqlc.arg('stale_seconds')::float8), false)::bool AS held
FROM whatsapp_accounts WHERE channel_id = sqlc.arg('channel_id');

-- The words of every bot of the other channels linked to a channel's
-- number, as the lease reads them, for a channel just linked.
-- name: WhatsAppSharedWords :many
SELECT coalesce(ob.trigger_word, '')::text
FROM whatsapp_accounts a
JOIN whatsapp_accounts o ON o.phone = a.phone AND o.channel_id <> a.channel_id
JOIN bots ob ON ob.channel_id = o.channel_id
WHERE a.channel_id = $1;

-- LockWhatsAppNumber holds every account on a channel's number, in one order,
-- so two edits of the words on one number take turns rather than both
-- passing a check the other is about to make false.
-- name: LockWhatsAppNumber :exec
SELECT channel_id FROM whatsapp_accounts
WHERE phone = (SELECT phone FROM whatsapp_accounts w WHERE w.channel_id = $1)
ORDER BY channel_id
FOR UPDATE;

-- The other channels linked to a channel's number, one row for each of
-- their bots, with its word: every message reaches each, so every word
-- counts.
-- name: ListWhatsAppSharers :many
SELECT o.channel_id, oc.team_id, oc.name, ob.trigger_word
FROM whatsapp_accounts a
JOIN whatsapp_accounts o ON o.phone = a.phone AND o.channel_id <> a.channel_id
JOIN channels oc ON oc.id = o.channel_id
JOIN bots ob ON ob.channel_id = o.channel_id
WHERE a.channel_id = $1
ORDER BY oc.name, o.channel_id, ob.created_at, ob.id;
