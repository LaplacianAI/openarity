-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A tap on a surface's choice, kept on the message it became: the surface it
-- answers, as the reply that showed it is named ("<run id>:<seq>"), and the
-- values chosen. Null for every other message. Nullable with no default, so
-- adding it rewrites no row.
ALTER TABLE messages ADD COLUMN choice jsonb;

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE messages DROP COLUMN choice;
