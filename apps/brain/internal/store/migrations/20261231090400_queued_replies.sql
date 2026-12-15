-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A run still waiting for a free slot 5 s after its message says so, once:
-- a reply of kind queued, in the session's order like every reply, so it goes
-- out before the opening line and the answer. text holds how many runs are
-- ahead, as it stood then. It is not the run's answer, so replies_one_per_run
-- (answer and apology only) leaves it be; its own index keeps it to one a run.
ALTER TABLE replies
    DROP CONSTRAINT replies_kind_known,
    ADD CONSTRAINT replies_kind_known
        CHECK (kind IN ('answer', 'apology', 'event', 'approval', 'notice', 'file', 'queued')) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- A queued line was sent or is moot once the kind is gone; the rest stay.
DELETE FROM replies WHERE kind = 'queued';

ALTER TABLE replies
    DROP CONSTRAINT replies_kind_known,
    ADD CONSTRAINT replies_kind_known
        CHECK (kind IN ('answer', 'apology', 'event', 'approval', 'notice', 'file')) NOT VALID;
