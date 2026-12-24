-- +goose Up
-- The rows already there, checked under a lock that lets them be read and
-- written meanwhile.
SET LOCAL lock_timeout = '3s';
ALTER TABLE chats VALIDATE CONSTRAINT chats_name_bounded;

-- +goose Down
-- Nothing to undo: a constraint validated is the constraint.
SELECT 1;
