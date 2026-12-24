-- Written only by the worker holding the run: HAVING drops the row when it
-- does not, so a worker that lost its run cannot interleave with the one that
-- has it. The aggregate always yields one row, so HAVING is what decides.
-- name: AppendRunEvent :one
INSERT INTO run_events (run_id, seq, kind, payload)
SELECT sqlc.arg('run_id')::uuid, coalesce(max(e.seq), 0) + 1,
       sqlc.arg('kind')::text, sqlc.arg('payload')::jsonb
FROM run_events e
WHERE e.run_id = sqlc.arg('run_id')::uuid
HAVING EXISTS (
    SELECT 1 FROM runs
    WHERE id = sqlc.arg('run_id')::uuid AND worker = sqlc.arg('worker')::text)
RETURNING seq;

-- One of the brain's own events on a run no worker is writing to, or one a
-- worker is: the caller holds the run's session (LockRunSession), which every
-- writer of a run's events takes, so the next seq is the caller's alone.
-- name: AppendBrainRunEvent :one
INSERT INTO run_events (run_id, seq, kind, payload)
SELECT sqlc.arg('run_id')::uuid, coalesce(max(e.seq), 0) + 1,
       sqlc.arg('kind')::text, sqlc.arg('payload')::jsonb
FROM run_events e
WHERE e.run_id = sqlc.arg('run_id')::uuid
RETURNING seq;

-- name: ListRunEvents :many
SELECT * FROM run_events
WHERE run_id = sqlc.arg('run_id') AND seq > sqlc.arg('after')::int
ORDER BY seq
LIMIT sqlc.arg('page_size');

-- An approval_decided event for each of these requests, on the run that
-- asked, for requests the brain answered itself: ended with their run, or
-- given up by a person who wrote again. Numbered after the run's last event,
-- in the order the requests were made. The caller holds the runs' session.
-- name: AppendDecidedEvents :exec
INSERT INTO run_events (run_id, seq, kind, payload)
SELECT a.run_id,
       coalesce((SELECT max(e.seq) FROM run_events e WHERE e.run_id = a.run_id), 0)
         + row_number() OVER (PARTITION BY a.run_id ORDER BY a.created_at, a.id),
       'approval_decided',
       jsonb_build_object('approval_id', a.id, 'decision', a.status,
                          'by', a.decided_by, 'via', a.decided_via)
         || CASE WHEN a.decision_scope IS NULL THEN '{}'::jsonb
                 ELSE jsonb_build_object('scope', a.decision_scope) END
         || CASE WHEN a.status = 'cancelled' AND a.decided_by IS NOT NULL
                 THEN '{"superseded": true}'::jsonb ELSE '{}'::jsonb END
FROM approvals a
WHERE a.id = ANY(sqlc.arg('ids')::uuid[]);

-- Whether a run called anything that could have read what someone else
-- wrote, as a run resumed from a wait made calls before it: a confirm may come
-- only before any read. Only a call to a tool named in quiet, or to one named
-- in acts whose arguments name an action in actions, read nothing; anything
-- else counts: a missing name, a list, arguments cut short or not JSON. The
-- arguments are read as the tool reads them, which refuses any key not
-- exactly its own.
-- name: RunCalledOtherThan :one
SELECT EXISTS (
    SELECT 1 FROM run_events
    WHERE run_id = sqlc.arg('run_id') AND kind = 'tool_call'
      AND NOT (
          coalesce(payload->>'name', '') = ANY(sqlc.arg('quiet')::text[])
          OR (coalesce(payload->>'name', '') = ANY(sqlc.arg('acts')::text[])
              AND coalesce(payload->>'truncated', 'false') = 'false'
              AND coalesce(CASE WHEN pg_input_is_valid(coalesce(payload->>'arguments', ''), 'jsonb')
                       THEN (payload->>'arguments')::jsonb->>'action' END, '') = ANY(sqlc.arg('actions')::text[]))
      )
)::bool AS called;

-- What a tree did lately, newest first, for a side answer to tell the person
-- (aside.go): each run's work as it reads in a line, not its words or its
-- results. Read a run at a time, newest first, so the key serves it.
-- name: ListTreeEventsTail :many
SELECT r.agent_name, e.kind, e.payload, e.created_at
FROM runs r
CROSS JOIN LATERAL (
    -- A call's arguments are never read: the work, not news of it; nor a
    -- surface's spec, of which the line says only that it was shown.
    SELECT ev.kind, (ev.payload - 'arguments'::text - 'spec'::text)::jsonb AS payload, ev.created_at, ev.seq FROM run_events ev
    WHERE ev.run_id = r.id
      AND ev.kind IN ('delegated', 'tool_call', 'plan', 'said', 'ui', 'asked', 'device', 'finished')
    ORDER BY ev.seq DESC
    LIMIT sqlc.arg('lines')::int
) e
WHERE r.root_run_id = sqlc.arg('root_run_id')::uuid
ORDER BY e.created_at DESC, r.id, e.seq DESC
LIMIT sqlc.arg('lines')::int;

-- The run_code call whose script made a run's call, or '' for the model's
-- own: what an approved call made after the wait is recorded under, as the
-- call that asked was. The latest call with the id, should a provider have
-- given an earlier one the same.
-- name: ToolCallParent :one
SELECT coalesce(payload->>'parent', '')::text AS parent
FROM run_events
WHERE run_id = sqlc.arg('run_id')::uuid AND kind = 'tool_call' AND payload->>'id' = sqlc.arg('call_id')::text
ORDER BY seq DESC
LIMIT 1;

-- The highest step a run's earlier executions recorded, 0 for none: a
-- resumed run numbers its steps on from it, and counts them against its
-- agent's MaxSteps, which the SDK counts per execution. Only a step written
-- as a JSON number in integer form, up to nine digits, counts: not a string,
-- a fraction, 10.0 or a negative. Any other is skipped, so a malformed event
-- can neither fail the resume nor be counted.
-- name: LastStep :one
SELECT coalesce(max((payload->>'step')::int), 0)::int AS step FROM run_events
WHERE run_id = sqlc.arg('run_id')::uuid AND kind = 'step'
  AND jsonb_typeof(payload->'step') = 'number' AND (payload->>'step') ~ '^[0-9]{1,9}$';

-- Which of these background delegates' reports run_id has a reported event
-- for already: a report given back and taken again is recorded once.
-- name: ReportedAlready :many
SELECT DISTINCT (payload->>'run_id')::uuid AS child
FROM run_events
WHERE run_id = sqlc.arg('run_id')::uuid AND kind = 'reported'
  AND payload->>'run_id' = ANY(sqlc.arg('children')::text[]);
