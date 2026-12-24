-- +goose Up
-- The rows already there, checked under a lock that lets them be read and
-- written meanwhile.
SET LOCAL lock_timeout = '3s';
ALTER TABLE memories
    VALIDATE CONSTRAINT memories_scope,
    VALIDATE CONSTRAINT memories_owner,
    VALIDATE CONSTRAINT memories_person;
ALTER TABLE memory_requests
    VALIDATE CONSTRAINT memory_requests_scope,
    VALIDATE CONSTRAINT memory_requests_about,
    VALIDATE CONSTRAINT memory_requests_person;

-- +goose Down
-- Nothing to undo: a constraint validated is the constraint.
SELECT 1;
