-- +goose Up
-- Whether what is known of someone was said, or written, by them: kept as it
-- is written, since who their account is let in as, and whether that user is
-- still there, can change after it. A constant default rewrites no row; the
-- lines kept before are few, and found by memories_person_idx.
SET LOCAL lock_timeout = '3s';
ALTER TABLE memories ADD COLUMN said_of_self boolean NOT NULL DEFAULT false;
UPDATE memories m SET said_of_self = true
FROM chat_people p
JOIN chats c ON c.id = p.chat_id
JOIN channel_senders cs ON cs.channel_id = c.channel_id AND cs.sender_ref = p.sender_ref
WHERE p.id = m.person_id AND m.person_id IS NOT NULL AND m.created_by = cs.user_id;

-- +goose Down
SET LOCAL lock_timeout = '3s';
ALTER TABLE memories DROP COLUMN said_of_self;
