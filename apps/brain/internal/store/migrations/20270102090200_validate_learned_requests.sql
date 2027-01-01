-- +goose Up
-- The rows already there, checked under a lock that lets them be read and
-- written meanwhile.
SET LOCAL lock_timeout = '3s';
ALTER TABLE memory_requests
    VALIDATE CONSTRAINT memory_requests_status,
    VALIDATE CONSTRAINT memory_requests_finished,
    VALIDATE CONSTRAINT memory_requests_source,
    VALIDATE CONSTRAINT memory_requests_found,
    VALIDATE CONSTRAINT memory_requests_same_as,
    VALIDATE CONSTRAINT memory_requests_changes;

-- +goose Down
-- Nothing to undo: a constraint validated is the constraint.
SELECT 1;
