-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A run's scripts (code mode) and the calls each made, so a run resumed after
-- its worker stopped mid-script can tell the model which calls finished and
-- which may or may not have happened. run_events cannot say it exactly: they
-- are written from a channel that may lag the tools. A cell is keyed by its
-- run_code call's id and its script (agent.CellKey).
CREATE TABLE code_cells (
    run_id     uuid NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    cell_key   text NOT NULL,
    started_at timestamptz NOT NULL,
    PRIMARY KEY (run_id, cell_key)
);

-- A run that closes what an earlier run in its transcript left open finds
-- the cell by its key alone.
CREATE INDEX code_cells_cell_key_idx ON code_cells (cell_key);

-- A call begun is 'started' until it ends: 'done', with what it returned or
-- why it failed, or 'suspended' when it asked to wait and was not made. A
-- 'started' row a run left is a call the worker stopped during.
CREATE TABLE code_calls (
    run_id   uuid   NOT NULL,
    cell_key text   NOT NULL,
    seq      bigint NOT NULL,
    tool     text   NOT NULL,
    args     jsonb  NOT NULL,
    state    text   NOT NULL,
    output   text   NOT NULL DEFAULT '',
    failure  text   NOT NULL DEFAULT '',
    files    bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (run_id, cell_key, seq),
    CONSTRAINT code_calls_cell_fk
        FOREIGN KEY (run_id, cell_key) REFERENCES code_cells (run_id, cell_key) ON DELETE CASCADE,
    CONSTRAINT code_calls_seq_positive CHECK (seq > 0),
    CONSTRAINT code_calls_state_known CHECK (state IN ('started', 'done', 'suspended')),
    CONSTRAINT code_calls_files_counted CHECK (files >= 0)
);

-- +goose Down
SET LOCAL lock_timeout = '3s';

DROP TABLE code_calls;
DROP TABLE code_cells;
