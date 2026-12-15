-- +goose Up
SET LOCAL lock_timeout = '3s';

-- The key a run's steers are left under (agent_steers.session): its
-- transcript, the conversation's, or for a run without one (a delegate, a
-- run from before shared transcripts) its own id. Every steer query in
-- runs.sql keys a run by this one function, so the rule is written once in
-- SQL; the loop that reads them keys its run the same way in Go
-- (transcriptOf, internal/runtime). A SQL function with a RETURN body is
-- inlined by the planner, so each query plans as it did with the coalesce
-- written out.
CREATE FUNCTION run_steer_key(run_transcript text, run_id uuid) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    RETURN coalesce(run_transcript, run_id::text);

-- +goose Down
SET LOCAL lock_timeout = '3s';

DROP FUNCTION run_steer_key(text, uuid);
