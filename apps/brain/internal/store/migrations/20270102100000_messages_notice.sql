-- +goose Up
SET LOCAL lock_timeout = '3s';

-- Whether nobody wrote a message: an app told an agent something, under the
-- name of whose app it is. What they said is learned from, and this is not it.
-- A constant default, so no row is written: a notice from before reads as words
-- of theirs, where a team learned already.
ALTER TABLE messages ADD COLUMN notice boolean NOT NULL DEFAULT false;

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE messages DROP COLUMN notice;
