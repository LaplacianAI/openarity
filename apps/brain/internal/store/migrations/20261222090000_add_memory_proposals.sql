-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A run's ask to remember something: kept as it was asked, and then what the
-- memory job made of it. The request stays once it is sorted, so a memory or
-- a proposal can say which run it came from, in which conversation and who
-- said it. The person who said it owns the row: deleting them deletes it.
CREATE TABLE memory_requests (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    team_id      uuid NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    run_id       uuid REFERENCES runs (id) ON DELETE SET NULL,
    session_id   uuid REFERENCES sessions (id) ON DELETE SET NULL,
    -- The run's agent; null for the built-in hub, which has no row.
    agent_id     uuid REFERENCES agents (id) ON DELETE SET NULL,
    -- Who spoke: the run's person.
    user_id      uuid REFERENCES users (id) ON DELETE CASCADE,
    scope        text NOT NULL,
    text         text NOT NULL,
    always       boolean NOT NULL DEFAULT false,
    -- A memory the run was given is wrong. With no text, nothing true
    -- replaces it.
    correction   boolean NOT NULL DEFAULT false,
    -- Whether someone who is not a member spoke in that session.
    outsider     boolean NOT NULL DEFAULT false,
    status       text NOT NULL DEFAULT 'queued',
    memory_id    uuid REFERENCES memories (id) ON DELETE SET NULL,
    proposal_id  uuid REFERENCES improvement_proposals (id) ON DELETE SET NULL,
    duplicate_of uuid REFERENCES memories (id) ON DELETE SET NULL,
    reason       text,
    created_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,

    CONSTRAINT memory_requests_scope CHECK (scope IN ('agent', 'team', 'conversation', 'user')),
    CONSTRAINT memory_requests_status CHECK (status IN ('queued', 'kept', 'proposed', 'duplicate', 'refused')),
    CONSTRAINT memory_requests_text_shaped CHECK ((text <> '' OR correction) AND length(text) <= 2000),
    CONSTRAINT memory_requests_finished CHECK ((status = 'queued') = (finished_at IS NULL)),
    -- The session or agent going leaves the request, and its outcome, behind:
    -- each keeps its own key for SET NULL, which a column list on these
    -- would need Postgres 15 for. These only check they are the team's, and
    -- a null satisfies them.
    CONSTRAINT memory_requests_session_in_team
        FOREIGN KEY (session_id, team_id) REFERENCES sessions (id, team_id),
    CONSTRAINT memory_requests_agent_in_team
        FOREIGN KEY (agent_id, team_id) REFERENCES agents (id, team_id)
);

-- What the sweep picks up: requests still queued, oldest first.
CREATE INDEX memory_requests_queued ON memory_requests (created_at) WHERE status = 'queued';
-- A run's requests, counted against its cap.
CREATE INDEX memory_requests_run ON memory_requests (run_id) WHERE run_id IS NOT NULL;
-- Each key's child column, so deleting what it names finds its requests.
CREATE INDEX memory_requests_team ON memory_requests (team_id);
CREATE INDEX memory_requests_user ON memory_requests (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX memory_requests_session ON memory_requests (session_id) WHERE session_id IS NOT NULL;
CREATE INDEX memory_requests_agent ON memory_requests (agent_id) WHERE agent_id IS NOT NULL;
CREATE INDEX memory_requests_memory ON memory_requests (memory_id) WHERE memory_id IS NOT NULL;
CREATE INDEX memory_requests_proposal ON memory_requests (proposal_id) WHERE proposal_id IS NOT NULL;
CREATE INDEX memory_requests_duplicate ON memory_requests (duplicate_of) WHERE duplicate_of IS NOT NULL;

-- A memory proposal: a fact for the team, an agent or a group conversation,
-- proposed from a run and kept once a person approves it. It changes no
-- agent's harness, so it has no agent unless it is an agent's memory, and no
-- scope of weakness. A conversation's memory names its session, so it goes
-- with the conversation and is shown only to who may read every one. The
-- checks and the key hold new rows now and are proven on the rows already
-- there by the next migration, without a lock that stops writes meanwhile.
ALTER TABLE improvement_proposals
    ALTER COLUMN agent_id DROP NOT NULL,
    ALTER COLUMN scope DROP NOT NULL,
    ADD COLUMN session_id uuid,
    ADD COLUMN memory_request_id uuid,
    DROP CONSTRAINT improvement_proposals_kind_known,
    ADD CONSTRAINT improvement_proposals_kind_known CHECK (kind IN (
        'instructions', 'description', 'skill_grant', 'skill_drop', 'skill_new', 'skill_edit',
        'server_grant', 'server_drop', 'tools_narrow', 'builtin_tool', 'tool_note',
        'limits', 'delegation', 'pattern',
        'memory_new', 'memory_edit', 'memory_drop')) NOT VALID,
    ADD CONSTRAINT improvement_proposals_harness CHECK (
        kind IN ('memory_new', 'memory_edit', 'memory_drop') OR
        (agent_id IS NOT NULL AND scope IS NOT NULL AND session_id IS NULL AND memory_request_id IS NULL)) NOT VALID,
    ADD CONSTRAINT improvement_proposals_memory CHECK (
        kind NOT IN ('memory_new', 'memory_edit', 'memory_drop') OR
        (scope IS NULL AND (agent_id IS NULL OR session_id IS NULL))) NOT VALID,
    ADD CONSTRAINT improvement_proposals_session
        FOREIGN KEY (session_id, team_id) REFERENCES sessions (id, team_id) ON DELETE CASCADE NOT VALID,
    ADD CONSTRAINT improvement_proposals_memory_request
        FOREIGN KEY (memory_request_id) REFERENCES memory_requests (id) ON DELETE SET NULL NOT VALID;

CREATE INDEX improvement_proposals_session_idx ON improvement_proposals (session_id) WHERE session_id IS NOT NULL;
CREATE INDEX improvement_proposals_memory_request_idx
    ON improvement_proposals (memory_request_id) WHERE memory_request_id IS NOT NULL;

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- Memory proposals cannot exist without these columns, so rolling back
-- deletes them, applied ones included. The memories they made stay, with
-- source run; only the record of who approved them goes.
DELETE FROM improvement_proposals WHERE kind IN ('memory_new', 'memory_edit', 'memory_drop');

ALTER TABLE improvement_proposals
    DROP CONSTRAINT improvement_proposals_memory_request,
    DROP CONSTRAINT improvement_proposals_session,
    DROP CONSTRAINT improvement_proposals_memory,
    DROP CONSTRAINT improvement_proposals_harness,
    DROP CONSTRAINT improvement_proposals_kind_known,
    ADD CONSTRAINT improvement_proposals_kind_known CHECK (kind IN (
        'instructions', 'description', 'skill_grant', 'skill_drop', 'skill_new', 'skill_edit',
        'server_grant', 'server_drop', 'tools_narrow', 'builtin_tool', 'tool_note',
        'limits', 'delegation', 'pattern')) NOT VALID,
    DROP COLUMN memory_request_id,
    DROP COLUMN session_id,
    ALTER COLUMN scope SET NOT NULL,
    ALTER COLUMN agent_id SET NOT NULL;

DROP TABLE memory_requests;
