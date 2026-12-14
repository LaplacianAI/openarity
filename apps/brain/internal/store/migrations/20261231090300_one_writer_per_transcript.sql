-- +goose NO TRANSACTION
-- +goose Up
-- One working top-level run per transcript: a run's transcript has one
-- writer, so a second queued, running or waiting run on it is refused here,
-- whichever path makes it. A delegate has no transcript of its own, nor has a
-- run from before transcripts were kept (both NULL), and NULLs never clash.
--
-- The rule was kept by a lock until now, so first make sure the data keeps
-- it: a transcript with two working top-level runs stops the migration, named,
-- for someone to finish or cancel one and run it again. The index is built
-- without holding writes, and a build that fails leaves an INVALID index
-- behind, which IF NOT EXISTS would take as done; so one left by an earlier
-- try is dropped first, of either index here.
-- +goose StatementBegin
DO $$
DECLARE
    dup text;
BEGIN
    IF EXISTS (SELECT 1 FROM pg_index i
               WHERE i.indexrelid = to_regclass('runs_one_writer') AND NOT i.indisvalid) THEN
        DROP INDEX runs_one_writer;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_index i
               WHERE i.indexrelid = to_regclass('runs_transcript_newest') AND NOT i.indisvalid) THEN
        DROP INDEX runs_transcript_newest;
    END IF;
    SELECT string_agg(d.transcript, ', ') INTO dup FROM (
        SELECT transcript FROM runs
        WHERE parent_run_id IS NULL AND transcript IS NOT NULL
          AND status IN ('queued', 'running', 'waiting')
        GROUP BY transcript HAVING count(*) > 1
        ORDER BY transcript
        LIMIT 10) d;
    IF dup IS NOT NULL THEN
        RAISE EXCEPTION 'runs_one_writer: these transcripts have more than one working top-level run (at most 10 shown): %; finish or cancel all but one of each, then migrate again', dup;
    END IF;
END $$;
-- +goose StatementEnd

CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS runs_one_writer ON runs (transcript)
WHERE parent_run_id IS NULL AND status IN ('queued', 'running', 'waiting');

-- A transcript's newest top-level run, which agent_transcript reads for every
-- run a conversation starts: without this it reads and sorts every run on the
-- key, as many as a long conversation has.
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_transcript_newest
ON runs (transcript, created_at DESC, id DESC) WHERE parent_run_id IS NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS runs_transcript_newest;
DROP INDEX CONCURRENTLY IF EXISTS runs_one_writer;
