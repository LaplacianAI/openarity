-- +goose Up
SET LOCAL lock_timeout = '3s';

-- Whether a message of an app has work go on that no words of its person led to:
-- they said yes to one step of what a schedule began, and were asked for no more.
-- A constant default, so no row is written.
ALTER TABLE messages ADD COLUMN unasked boolean NOT NULL DEFAULT false;

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE messages DROP COLUMN unasked;
