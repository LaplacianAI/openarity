-- name: CreateAttachment :one
INSERT INTO attachments (
    message_id, session_id, team_id,
    object_key, key_version, media_type, size_bytes, filename
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: ListAttachmentsByMessage :many
SELECT * FROM attachments
WHERE message_id = sqlc.arg('message_id')::uuid
ORDER BY created_at, id;

-- Everything a session has accumulated, which is what an agent reads to
-- answer "the file I sent earlier" — a message can name one that arrived
-- twenty messages ago. Straight off attachments.session_id rather than
-- through messages: no index can express that join, so it reads every message
-- in the session and every attachment in the database to return a few.
--
-- Ordered newest first and paged on (created_at, id), matching messages and
-- sessions: a page boundary has to be a total order, and created_at repeats
-- when several files arrive on one delivery.
--
-- people_only leaves out the files a run's tools returned, which have no
-- message: the API lists a person's files by the message that sent them.
--
-- name: ListAttachmentsBySession :many
SELECT * FROM attachments
WHERE session_id = sqlc.arg('session_id')
  AND (NOT sqlc.arg('people_only')::bool OR message_id IS NOT NULL)
  -- A tool's file is for work on the transcript of the run it was returned
  -- to, and everyone's once sent. With no reader, a person's own look at the
  -- conversation, all of them.
  AND (sqlc.narg('reader')::uuid IS NULL OR message_id IS NOT NULL OR sent_at IS NOT NULL
       OR same_work(run_id, sqlc.narg('reader')::uuid))
  AND (NOT sqlc.arg('use_cursor')::bool
   OR (created_at, id) < (sqlc.arg('after_created_at')::timestamptz, sqlc.arg('after_id')::uuid))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg('page_size');

-- The bytes route's scope check, done in SQL rather than in Go. The handler
-- has already resolved the session and proven the caller may read it; naming
-- the session here means an attachment from another conversation is a missing
-- row rather than a comparison somebody has to remember to write.
--
-- name: GetAttachmentInSession :one
SELECT * FROM attachments
WHERE id = sqlc.arg('id')::uuid AND session_id = sqlc.arg('session_id')::uuid
  -- A tool's file is for work on the transcript of the run it was returned
  -- to, and everyone's once sent. With no reader, a person's own look at the
  -- conversation, all of them.
  AND (sqlc.narg('reader')::uuid IS NULL OR message_id IS NOT NULL OR sent_at IS NOT NULL
       OR same_work(run_id, sqlc.narg('reader')::uuid));

-- A file a tool returned, kept for the conversation its run is in. Its
-- source is the run's call, so it has no message; the run and the session
-- are named as a pair, so a run of another session cannot be.
--
-- name: CreateToolAttachment :one
INSERT INTO attachments (
    session_id, team_id, run_id, tool, call_id,
    object_key, key_version, media_type, size_bytes, filename
)
VALUES (
    sqlc.arg('session_id'), sqlc.arg('team_id'), sqlc.arg('run_id'), sqlc.arg('tool'), sqlc.arg('call_id'),
    sqlc.arg('object_key'), 1, sqlc.arg('media_type'), sqlc.arg('size_bytes'), sqlc.arg('filename')
)
RETURNING *;

-- How many files a run kept with one tool, keep_file's: a run resumed keeps
-- to the twenty it may keep, counting those before.
-- name: CountRunKeptFiles :one
SELECT count(*) FROM attachments WHERE run_id = sqlc.arg('run_id')::uuid AND tool = sqlc.arg('tool')::text;

-- A tool's file sent to the conversation: everyone's there from now on.
-- name: MarkAttachmentSent :exec
UPDATE attachments SET sent_at = now() WHERE id = sqlc.arg('id')::uuid AND sent_at IS NULL;
