-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A run's scripts (code mode) and the calls each made, so a run that carries
-- on after its worker stopped mid-script can tell the model which calls
-- finished and which may or may not have happened. run_events cannot say it
-- exactly: they are written from a channel that may lag the tools. A cell is
-- keyed by its run_code call's id and its script (agent.CellKey).
CREATE TABLE code_cells (
    run_id     uuid NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    cell_key   text NOT NULL,
    started_at timestamptz NOT NULL,
    PRIMARY KEY (run_id, cell_key)
);

-- Only what the account needs: the tool, how far the call got, and a short
-- failure. No arguments and no result are kept, so a tool's data is not held
-- a second time; nothing runs a script again from its record.
-- A call begun is 'started' until it ends: 'done', or 'suspended' when it
-- asked to wait and was not made. A 'started' row a run left is a call the
-- worker stopped during.
CREATE TABLE code_calls (
    run_id   uuid   NOT NULL,
    cell_key text   NOT NULL,
    seq      bigint NOT NULL,
    tool     text   NOT NULL,
    state    text   NOT NULL,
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
