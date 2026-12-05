-- +goose Up
SET LOCAL lock_timeout = '3s';

-- What a team's agents remember: one short fact a row. A row is only ever
-- real: a proposed memory lives in improvement_proposals until it is
-- approved. An edit is a new row that replaces the old one, which is kept as
-- 'replaced'; a drop keeps the row as 'dropped'. A person's own memory is
-- deleted, never kept.
CREATE TABLE memories (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    team_id     uuid NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    scope       text NOT NULL,
    agent_id    uuid,
    session_id  uuid,
    user_id     uuid,
    text        text NOT NULL,
    always      boolean NOT NULL DEFAULT false,
    valid_until date,
    status      text NOT NULL DEFAULT 'active',
    replaces    uuid REFERENCES memories (id) ON DELETE SET NULL,
    source      text NOT NULL,
    from_run_id uuid REFERENCES runs (id) ON DELETE SET NULL,
    created_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    changed_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    changed_at  timestamptz NOT NULL DEFAULT now(),
    used_at     timestamptz,

    CONSTRAINT memories_scope CHECK (scope IN ('agent', 'team', 'conversation', 'user')),
    CONSTRAINT memories_owner CHECK (
        (scope = 'agent'        AND agent_id IS NOT NULL   AND session_id IS NULL AND user_id IS NULL) OR
        (scope = 'team'         AND agent_id IS NULL       AND session_id IS NULL AND user_id IS NULL) OR
        (scope = 'conversation' AND session_id IS NOT NULL AND agent_id IS NULL   AND user_id IS NULL) OR
        (scope = 'user'         AND user_id IS NOT NULL    AND agent_id IS NULL   AND session_id IS NULL)),
    CONSTRAINT memories_status CHECK (status IN ('active', 'replaced', 'dropped')),
    CONSTRAINT memories_source CHECK (source IN ('person', 'run', 'extractor', 'improver')),
    -- The team's memory_max_chars is the rule; this is the ceiling it may be
    -- raised to.
    CONSTRAINT memories_text_shaped CHECK (text <> '' AND length(text) <= 2000),
    CONSTRAINT memories_agent FOREIGN KEY (agent_id, team_id) REFERENCES agents (id, team_id) ON DELETE CASCADE,
    CONSTRAINT memories_session FOREIGN KEY (session_id, team_id) REFERENCES sessions (id, team_id) ON DELETE CASCADE,
    CONSTRAINT memories_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);

-- A run's always memories, read as its prompt is built.
CREATE INDEX memories_always ON memories (team_id, scope, agent_id, session_id, user_id)
    WHERE status = 'active' AND always;

-- One owner's memories, newest first, for the lists and their cursor.
CREATE INDEX memories_owner_list
    ON memories (team_id, scope, agent_id, session_id, user_id, created_at DESC, id DESC);

-- The replaced row's history, read back along the chain.
CREATE INDEX memories_replaces ON memories (replaces) WHERE replaces IS NOT NULL;

ALTER TABLE team_settings
    ADD COLUMN memory               boolean  NOT NULL DEFAULT true,
    ADD COLUMN memory_user          boolean  NOT NULL DEFAULT true,
    ADD COLUMN memory_max_chars     smallint NOT NULL DEFAULT 500,
    ADD COLUMN memory_always_bytes  integer  NOT NULL DEFAULT 2048,
    ADD COLUMN memory_max_per_owner integer  NOT NULL DEFAULT 200,
    ADD CONSTRAINT team_settings_memory_max_chars CHECK (memory_max_chars BETWEEN 100 AND 2000),
    ADD CONSTRAINT team_settings_memory_always_bytes CHECK (memory_always_bytes BETWEEN 512 AND 8192),
    ADD CONSTRAINT team_settings_memory_max_per_owner CHECK (memory_max_per_owner BETWEEN 10 AND 1000);

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE team_settings
    DROP COLUMN memory,
    DROP COLUMN memory_user,
    DROP COLUMN memory_max_chars,
    DROP COLUMN memory_always_bytes,
    DROP COLUMN memory_max_per_owner;

DROP TABLE memories;
