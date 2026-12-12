-- +goose NO TRANSACTION
-- +goose Up
-- What agents said before posts, where the event holds it: replies and
-- questions from their events, answers from the runs that gave them. Blocks
-- shown and files sent are not recovered: their words need the brain's own
-- rendering, and nothing read them back before. Events the session-seq
-- backfill never numbered have no place in the order and are skipped.
--
-- A thousand runs a transaction, in id order, so each batch holds only its
-- own rows and commits, and the startup is not one long statement. A post
-- already there is kept, so the batches never clash with the posts a new
-- brain writes meanwhile.
--
-- An older brain still running during the deploy writes its events without
-- posts. Those of runs a batch already passed are not recovered: they stay
-- on the run's stream, and only the conversation read back lacks them. This
-- runs once, as every migration does.
--
-- Text is cut to 65536 characters here and to as many bytes in the brain:
-- far past what any reader takes (the history tool reads 2000 characters,
-- the sessions list 140), so the two cuts never differ in what is read.
-- +goose StatementBegin
DO $$
DECLARE
    last uuid := '00000000-0000-0000-0000-000000000000';
    upto uuid;
BEGIN
    LOOP
        -- The thousandth id past the last batch, or the last one there is.
        SELECT id INTO upto FROM (
            SELECT id FROM runs WHERE id > last ORDER BY id LIMIT 1000
        ) batch ORDER BY id DESC LIMIT 1;
        EXIT WHEN upto IS NULL;

        INSERT INTO posts (session_id, session_seq, run_id, event_seq, agent_id, agent_name, kind, text, created_at)
        SELECT e.session_id, e.session_seq, e.run_id, e.seq, r.agent_id, r.agent_name,
               CASE e.kind WHEN 'said' THEN 'said' ELSE 'asked' END,
               left(CASE e.kind WHEN 'said' THEN e.payload->>'text' ELSE e.payload->>'question' END, 65536),
               e.created_at
        FROM run_events e
        JOIN runs r ON r.id = e.run_id
        WHERE e.run_id > last AND e.run_id <= upto
          AND e.kind IN ('said', 'asked')
          AND e.session_id IS NOT NULL AND e.session_seq IS NOT NULL
          AND btrim(coalesce(CASE e.kind WHEN 'said' THEN e.payload->>'text' ELSE e.payload->>'question' END, ''), E' \t\r\n') <> ''
        ON CONFLICT DO NOTHING;

        INSERT INTO posts (session_id, session_seq, run_id, event_seq, agent_id, agent_name, kind, text, created_at)
        SELECT e.session_id, e.session_seq, e.run_id, e.seq, r.agent_id, r.agent_name,
               'answer', left(r.output, 65536), e.created_at
        FROM run_events e
        JOIN runs r ON r.id = e.run_id
        WHERE e.run_id > last AND e.run_id <= upto
          AND e.kind = 'finished'
          AND e.session_id IS NOT NULL AND e.session_seq IS NOT NULL
          AND r.parent_run_id IS NULL AND r.status = 'succeeded'
          AND btrim(coalesce(r.output, ''), E' \t\r\n') NOT IN ('', '[silent]')
        ON CONFLICT DO NOTHING;

        last := upto;
        COMMIT;
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
-- The table, and what it holds, go with the migration before.
SELECT 1;
