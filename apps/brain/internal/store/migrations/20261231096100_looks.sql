-- +goose Up
SET LOCAL lock_timeout = '3s';

-- The computer a run may work: the one its message was said on, where its
-- person lets agents use it, or that of the run that handed it the work. NULL
-- is every other run. Proven, and indexed, in the next migration.
ALTER TABLE runs
    ADD COLUMN device_id uuid,
    ADD CONSTRAINT runs_device_fkey FOREIGN KEY (device_id)
        REFERENCES devices (id) ON DELETE SET NULL NOT VALID;

-- What a run was shown of the computer it works, for as long as it goes on: the
-- window that came with its message, whose call is '', and the answers to its
-- looks. The words of a window are here and nowhere else.
CREATE TABLE looks (
    id      uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id  uuid NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    call_id text NOT NULL,
    -- Whether it is answered, or why not yet: its steps go on, or its person is
    -- asked something there first. at is when that was last said.
    state   text NOT NULL,
    at      timestamptz NOT NULL DEFAULT now(),
    -- What was done, a line for each step; why they stopped, if they did; and
    -- the window as it is then, NULL where there is none to show.
    done    text[] NOT NULL DEFAULT '{}',
    problem text NOT NULL DEFAULT '',
    screen  text,
    -- An answer that came too late for its own look is read with the next.
    read    boolean NOT NULL DEFAULT false,
    CONSTRAINT looks_one_answer UNIQUE (run_id, call_id),
    CONSTRAINT looks_state_known CHECK (state IN ('working', 'asking', 'answered')),
    CONSTRAINT looks_call_length CHECK (char_length(call_id) <= 255)
);

-- They go as the run ends, however it does and whoever ends it: its worker, a
-- stop, or the sweep. For each row and not once a statement, as a run ends by
-- itself, and only the end of one is looked at.
-- +goose StatementBegin
CREATE FUNCTION runs_forget_looks() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM looks WHERE run_id = NEW.id;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER runs_forget_looks
    AFTER UPDATE OF finished_at ON runs
    FOR EACH ROW WHEN (OLD.finished_at IS NULL AND NEW.finished_at IS NOT NULL)
    EXECUTE FUNCTION runs_forget_looks();

-- What a run asks of its person's computer: a step, or an answer to its look.
-- NOT VALID, as every replacement of this check has been; the next migration
-- validates it.
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered', 'ui', 'reported', 'approval_prompted',
    'app', 'app_called', 'handed', 'device')) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

DELETE FROM run_events WHERE kind = 'device';
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered', 'ui', 'reported', 'approval_prompted',
    'app', 'app_called', 'handed')) NOT VALID;

DROP TRIGGER runs_forget_looks ON runs;
DROP FUNCTION runs_forget_looks();
DROP TABLE looks;
ALTER TABLE runs DROP COLUMN device_id;
