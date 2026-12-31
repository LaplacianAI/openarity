-- +goose Up
-- Ten hand-overs a chain, not five: an agent that hands parts to three others
-- and is handed each back makes six, so the last was refused and the chat
-- waited for a person. A team at five is one that never said, or cannot be
-- told from one, so it moves too; any other number is kept. A chain already
-- begun keeps its own limit.
SET LOCAL lock_timeout = '3s';
ALTER TABLE team_settings ALTER COLUMN max_handovers SET DEFAULT 10;
UPDATE team_settings SET max_handovers = 10 WHERE max_handovers = 5;

-- +goose Down
-- The default alone: which teams were moved is not kept, and ten is a limit a
-- team could always have.
SET LOCAL lock_timeout = '3s';
ALTER TABLE team_settings ALTER COLUMN max_handovers SET DEFAULT 5;
