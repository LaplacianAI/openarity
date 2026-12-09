-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A run showing its person something beyond words (show): a ui event, the
-- A2UI message the person's client draws as it can. NOT VALID, as every
-- replacement of this check has been.
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered', 'ui')) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- What a run showed goes: on a channel its text stays, in a reply sent or
-- sending; the stored surface itself, the only record of its components, is
-- lost.
DELETE FROM run_events WHERE kind = 'ui';
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered')) NOT VALID;
