-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A run asking its person something it cannot go on without (ask): the
-- question, kept until a person's next message answers it or the team's
-- approval time passes. The run parks as it does for an approval; the
-- question reaches the person in the message its root sends as it parks, and
-- the answer is told to the run that asked when its root resumes. told_at is
-- when that run was told, as an approval's is.
CREATE TABLE questions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    team_id     uuid NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    run_id      uuid NOT NULL,
    root_run_id uuid NOT NULL,
    session_id  uuid NOT NULL,
    -- The call that asked, so the same call asked again is the same question.
    call_id     text NOT NULL,
    question    text NOT NULL,
    status      text NOT NULL DEFAULT 'pending',
    answer      text,
    answered_by uuid REFERENCES users(id) ON DELETE SET NULL,
    -- The message that answered, so it is never also a run's input.
    message_id  uuid,
    expires_at  timestamptz NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    ended_at    timestamptz,
    told_at     timestamptz,

    CONSTRAINT questions_run_in_team
        FOREIGN KEY (run_id, team_id) REFERENCES runs (id, team_id) ON DELETE CASCADE,
    CONSTRAINT questions_root_in_team
        FOREIGN KEY (root_run_id, team_id) REFERENCES runs (id, team_id) ON DELETE CASCADE,
    CONSTRAINT questions_session_in_team
        FOREIGN KEY (session_id, team_id) REFERENCES sessions (id, team_id) ON DELETE CASCADE,
    CONSTRAINT questions_message_fk
        FOREIGN KEY (message_id) REFERENCES messages (id) ON DELETE SET NULL,
    CONSTRAINT questions_status_known CHECK (status IN ('pending', 'answered', 'expired', 'cancelled')),
    CONSTRAINT questions_answered_has_answer CHECK ((status = 'answered') = (answer IS NOT NULL)),
    CONSTRAINT questions_ended_when_ended CHECK ((status = 'pending') = (ended_at IS NULL)),
    CONSTRAINT questions_told_after_ended CHECK (told_at IS NULL OR status <> 'pending'),
    CONSTRAINT questions_call_id_length CHECK (length(call_id) BETWEEN 1 AND 255),
    CONSTRAINT questions_question_length CHECK (length(question) BETWEEN 1 AND 4000)
);
CREATE UNIQUE INDEX questions_call_key ON questions (run_id, call_id);
CREATE INDEX questions_pending_root_idx ON questions (root_run_id, created_at) WHERE status = 'pending';
CREATE INDEX questions_due_idx ON questions (expires_at) WHERE status = 'pending';
-- Whole, not partial: a run or team deleted cascades here, ended ones too.
CREATE INDEX questions_root_idx ON questions (root_run_id);
CREATE INDEX questions_team_idx ON questions (team_id);
-- Every message in a conversation asks what it answers, and a session
-- deleted cascades here: whole, by when each was asked.
CREATE INDEX questions_session_idx ON questions (session_id, created_at);
CREATE INDEX questions_message_idx ON questions (message_id) WHERE message_id IS NOT NULL;
CREATE INDEX questions_answered_by_idx ON questions (answered_by) WHERE answered_by IS NOT NULL;

-- A run that waits only on questions waits for 'question', so its parent and
-- the stream say it waits for an answer, not an approval. NOT VALID, both
-- checks proven in the next migration.
ALTER TABLE runs DROP CONSTRAINT runs_waiting_for_known;
ALTER TABLE runs ADD CONSTRAINT runs_waiting_for_known CHECK (
    waiting_for IS NULL OR waiting_for IN ('approval', 'sandbox', 'question')) NOT VALID;

-- What a run asked, and how it was answered, on its events.
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered')) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

DELETE FROM run_events WHERE kind IN ('asked', 'answered');
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said')) NOT VALID;

-- A run waiting on a question waits on a person, as it did before questions.
UPDATE runs SET waiting_for = 'approval' WHERE waiting_for = 'question';
ALTER TABLE runs DROP CONSTRAINT runs_waiting_for_known;
ALTER TABLE runs ADD CONSTRAINT runs_waiting_for_known CHECK (
    waiting_for IS NULL OR waiting_for IN ('approval', 'sandbox')) NOT VALID;

DROP TABLE questions;
