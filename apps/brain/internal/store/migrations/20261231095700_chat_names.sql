-- +goose Up
-- What a chat is called, as its platform last said ("#finance"), so a person
-- can tell one from another; '' until it is read. missing_scopes is what the
-- channel's app must be given before its platform says who is in the chat, as
-- the last read was refused; empty for one that worked. Constant defaults
-- rewrite no row.
SET LOCAL lock_timeout = '3s';
ALTER TABLE chats
    ADD COLUMN name text NOT NULL DEFAULT '',
    ADD COLUMN missing_scopes text[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT chats_name_bounded CHECK (char_length(name) <= 128) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';
ALTER TABLE chats
    DROP CONSTRAINT chats_name_bounded,
    DROP COLUMN name,
    DROP COLUMN missing_scopes;
