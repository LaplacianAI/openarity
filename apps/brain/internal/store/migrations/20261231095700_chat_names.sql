-- +goose Up
-- What a chat is called, as its platform last said ("#finance"), so a person
-- can tell one from another, and when it was read; '' and null until it is.
-- missing_scopes is what the
-- channel's app must be given before its platform says who is in the chat, as
-- the last read was refused; empty for one that worked. Constant defaults
-- rewrite no row.
SET LOCAL lock_timeout = '3s';
ALTER TABLE chats
    ADD COLUMN name text NOT NULL DEFAULT '',
    ADD COLUMN name_read_at timestamptz,
    ADD COLUMN missing_scopes text[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT chats_name_bounded CHECK (char_length(name) <= 128) NOT VALID;

-- Every account that is the person someone in a chat is: theirs there, and the
-- others let in as the same user.
CREATE VIEW same_person AS
SELECT p.id AS person_id, c.team_id, c.channel_id, p.sender_ref
FROM chat_people p JOIN chats c ON c.id = p.chat_id
UNION ALL
SELECT p.id, c.team_id, o.channel_id, o.sender_ref
FROM chat_people p JOIN chats c ON c.id = p.chat_id
JOIN channel_senders s ON s.channel_id = c.channel_id AND s.sender_ref = p.sender_ref
JOIN channel_senders o ON o.user_id = s.user_id;

-- +goose Down
SET LOCAL lock_timeout = '3s';
DROP VIEW same_person;
ALTER TABLE chats
    DROP CONSTRAINT chats_name_bounded,
    DROP COLUMN name,
    DROP COLUMN name_read_at,
    DROP COLUMN missing_scopes;
