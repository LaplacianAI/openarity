-- +goose Up
SET LOCAL lock_timeout = '3s';

-- What a run at a person's computer has going on behind it: calls that were
-- answered before they were done, so that it hears its person meanwhile. A row
-- outlives the worker that makes the call, so a run taken up again knows of it,
-- and whoever stops one need not be that worker.
CREATE TABLE run_behind (
    run_id   uuid NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    -- Its number in the run, by which the agent and the person name it.
    n        integer NOT NULL,
    call_id  text NOT NULL,
    tool     text NOT NULL,
    began_at timestamptz NOT NULL DEFAULT now(),
    -- When its person asked to stop it, and when it was over, with what came of
    -- it: kept until the run has read that.
    stop_at  timestamptz,
    ended_at timestamptz,
    -- What became of it. None is that nobody knows: it was cut off.
    state    text CONSTRAINT run_behind_state_known CHECK (state IN ('done', 'failed', 'stopped')),
    output   text NOT NULL DEFAULT '',
    told_at  timestamptz,
    PRIMARY KEY (run_id, n)
);

-- They go as the run ends, however it does and whoever ends it, as its looks do
-- (runs_forget_looks).
-- +goose StatementBegin
CREATE FUNCTION runs_forget_behind() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM run_behind WHERE run_id = NEW.id;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER runs_forget_behind
    AFTER UPDATE OF finished_at ON runs
    FOR EACH ROW WHEN (OLD.finished_at IS NULL AND NEW.finished_at IS NOT NULL)
    EXECUTE FUNCTION runs_forget_behind();

-- What goes on behind a run, as it begins and as it is over. NOT VALID, as every
-- replacement of this check has been; the next migration validates it.
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered', 'ui', 'reported', 'approval_prompted',
    'app', 'app_called', 'handed', 'device', 'behind')) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

DELETE FROM run_events WHERE kind = 'behind';
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered', 'ui', 'reported', 'approval_prompted',
    'app', 'app_called', 'handed', 'device')) NOT VALID;

DROP TRIGGER runs_forget_behind ON runs;
DROP FUNCTION runs_forget_behind();
DROP TABLE run_behind;
