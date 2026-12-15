-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A root reading a background delegate's report (reported), and a request
-- of a delegate in the background put to the root's conversation at once
-- (approval_prompted), whose reply is named by that event. NOT VALID, as
-- every replacement of this check has been; proven in the next migration.
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered', 'ui', 'reported', 'approval_prompted')) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- Where a root read a report, and what named a prompt, go; the reports and
-- the requests themselves stay, on their runs and in approvals.
DELETE FROM run_events WHERE kind IN ('reported', 'approval_prompted');
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered', 'ui')) NOT VALID;
