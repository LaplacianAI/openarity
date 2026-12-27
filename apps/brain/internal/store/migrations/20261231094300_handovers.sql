-- +goose Up
SET LOCAL lock_timeout = '3s';

-- An agent handing work to another in a conversation (a tag): the team says
-- whether its agents may, and how many hand-overs one chain takes. On by
-- default, five per chain.
ALTER TABLE team_settings
    ADD COLUMN handovers     boolean NOT NULL DEFAULT true,
    ADD COLUMN max_handovers integer NOT NULL DEFAULT 5,
    ADD CONSTRAINT team_settings_max_handovers_range CHECK (max_handovers BETWEEN 1 AND 20);

-- A chain is everything handed on from one run nothing handed over: a
-- person's message, a schedule's or an API run. It keeps the limit and the
-- budget it began with, so a setting changed mid-chain moves neither.
-- Stopped, nothing more is handed on in it.
CREATE TABLE chains (
    id            uuid PRIMARY KEY,
    team_id       uuid NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    session_id    uuid NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    -- The run the chain began with: the root of the first run that handed
    -- over. Nulled when that run is deleted; the chain is still the chain.
    started_by_run uuid REFERENCES runs(id) ON DELETE SET NULL,
    max_handovers integer NOT NULL,
    token_budget  integer NOT NULL,
    stopped_at    timestamptz,
    stopped_by    uuid REFERENCES users(id) ON DELETE SET NULL,
    -- When the chat was told the chain reached its limit: once a chain, so
    -- a second post past the limit says nothing more.
    limit_said_at timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chains_max_handovers_range CHECK (max_handovers BETWEEN 1 AND 20),
    CONSTRAINT chains_budget_positive CHECK (token_budget > 0),
    CONSTRAINT chains_id_team_key UNIQUE (id, team_id),
    CONSTRAINT chains_session_in_team FOREIGN KEY (session_id, team_id) REFERENCES sessions (id, team_id),
    CONSTRAINT chains_stopped_by_when_stopped CHECK (stopped_by IS NULL OR stopped_at IS NOT NULL)
);
-- A team's chains, for a team's delete; a conversation's, for its chain line.
CREATE INDEX chains_team_idx ON chains (team_id);
CREATE INDEX chains_session_idx ON chains (session_id, created_at DESC);

-- What a run is in a chain: hop 0 is the run the chain began with, 1 the
-- first handed one. Null for every run until one hands over. Nullable, with
-- no default, so adding them rewrites nothing; the key and the checks are
-- NOT VALID, proven in the next migration under a lock that lets writes
-- through, and the index is built in the one after, concurrently.
-- Deleting a chain nulls chain_id and keeps chain_hop, so the check goes
-- one way only: a hop without a chain is a run whose chain is gone.
ALTER TABLE runs
    ADD COLUMN chain_id  uuid,
    ADD COLUMN chain_hop integer,
    ADD CONSTRAINT runs_chain_id_fkey FOREIGN KEY (chain_id) REFERENCES chains (id) ON DELETE SET NULL NOT VALID,
    ADD CONSTRAINT runs_chain_in_team FOREIGN KEY (chain_id, team_id) REFERENCES chains (id, team_id) NOT VALID,
    ADD CONSTRAINT runs_chain_hop_with_chain CHECK (chain_id IS NULL OR chain_hop IS NOT NULL) NOT VALID,
    ADD CONSTRAINT runs_chain_hop_range CHECK (chain_hop IS NULL OR chain_hop BETWEEN 0 AND 20) NOT VALID;

-- One hand-over: the post that tagged, the agent it went to, and what became
-- of it. A row is written pending in the transaction that stores the post,
-- and is the outbox the gateway's hand-over job drains: it is started (a new
-- run), steered (the agent was at work), woken (it was parked), or refused,
-- with why. One post hands each agent over once.
CREATE TABLE handovers (
    id          uuid PRIMARY KEY,
    chain_id    uuid NOT NULL REFERENCES chains(id) ON DELETE CASCADE,
    team_id     uuid NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    session_id  uuid NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    from_run_id uuid REFERENCES runs(id) ON DELETE SET NULL,
    -- The tagging post: the said event of from_run_id it was (posts.event_seq).
    event_seq   integer NOT NULL,
    from_agent  text NOT NULL,
    to_agent_id uuid NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    -- The bot the agent answers through here; null where replies carry the
    -- agent (custom, the dashboard).
    to_bot_id   uuid REFERENCES bots(id) ON DELETE SET NULL,
    hop         integer NOT NULL,
    text        text NOT NULL,
    state       text NOT NULL DEFAULT 'pending',
    run_id      uuid REFERENCES runs(id) ON DELETE SET NULL,
    reason      text,
    -- Deliveries that failed: one that keeps failing is refused after a few,
    -- rather than holding up every hand-over behind it.
    attempts    integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    done_at     timestamptz,
    -- Every key held to the hand-over's own team, as a run's bot is
    -- (runs_bot_in_team); a null bot satisfies its key.
    CONSTRAINT handovers_chain_in_team FOREIGN KEY (chain_id, team_id) REFERENCES chains (id, team_id),
    CONSTRAINT handovers_session_in_team FOREIGN KEY (session_id, team_id) REFERENCES sessions (id, team_id),
    CONSTRAINT handovers_agent_in_team FOREIGN KEY (to_agent_id, team_id) REFERENCES agents (id, team_id),
    CONSTRAINT handovers_bot_in_team FOREIGN KEY (to_bot_id, team_id) REFERENCES bots (id, team_id),
    CONSTRAINT handovers_state_known CHECK (state IN ('pending', 'started', 'steered', 'woken', 'refused')),
    CONSTRAINT handovers_hop_range CHECK (hop BETWEEN 1 AND 20),
    CONSTRAINT handovers_attempts_counted CHECK (attempts >= 0),
    CONSTRAINT handovers_done_when_done CHECK ((state = 'pending') = (done_at IS NULL)),
    CONSTRAINT handovers_reason_when_refused CHECK (state <> 'refused' OR reason IS NOT NULL)
);
CREATE UNIQUE INDEX handovers_post_agent_key ON handovers (from_run_id, event_seq, to_agent_id);
CREATE INDEX handovers_pending_idx ON handovers (attempts, created_at) WHERE state = 'pending';
-- No two hand-overs taken up in a chain share a hop: a refused one gives
-- its hop back. Deciding holds the conversation, so this never fires; it
-- is the database's word for it.
CREATE UNIQUE INDEX handovers_chain_hop_key ON handovers (chain_id, hop) WHERE state <> 'refused';
CREATE INDEX handovers_chain_idx ON handovers (chain_id);
CREATE INDEX handovers_run_idx ON handovers (run_id) WHERE run_id IS NOT NULL;
CREATE INDEX handovers_team_idx ON handovers (team_id);
CREATE INDEX handovers_to_agent_idx ON handovers (to_agent_id);
CREATE INDEX handovers_to_bot_idx ON handovers (to_bot_id) WHERE to_bot_id IS NOT NULL;

-- Which bots a conversation has: a bot is in a chat once the platform has
-- delivered a message of it through that bot (Slack sends a thread's event
-- to every app in it). The only sign the brain has that a bot can answer
-- there, short of asking each platform.
CREATE TABLE session_bots (
    session_id uuid NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    bot_id     uuid NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
    first_seen timestamptz NOT NULL DEFAULT now(),
    last_seen  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (session_id, bot_id)
);
CREATE INDEX session_bots_bot_idx ON session_bots (bot_id);

-- A run telling its conversation what became of a hand-over (handed), on the
-- conversation's stream. NOT VALID, as every replacement of this check has
-- been; the next migration validates it.
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered', 'ui', 'reported', 'approval_prompted',
    'app', 'app_called', 'handed')) NOT VALID;

-- The brain's one line to a chat about its chain (chain): that it stopped
-- after its hand-overs, or that a person stopped it. Posted as the run it
-- is about, like any reply, so it goes out as that run's bot.
ALTER TABLE replies
    DROP CONSTRAINT replies_kind_known,
    ADD CONSTRAINT replies_kind_known
        CHECK (kind IN ('answer', 'apology', 'event', 'approval', 'notice', 'file', 'queued', 'chain')) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- A chain line was sent or is moot once the kind is gone.
DELETE FROM replies WHERE kind = 'chain';
ALTER TABLE replies
    DROP CONSTRAINT replies_kind_known,
    ADD CONSTRAINT replies_kind_known
        CHECK (kind IN ('answer', 'apology', 'event', 'approval', 'notice', 'file', 'queued')) NOT VALID;

DELETE FROM run_events WHERE kind = 'handed';
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered', 'ui', 'reported', 'approval_prompted',
    'app', 'app_called')) NOT VALID;

DROP TABLE session_bots;
DROP TABLE handovers;
ALTER TABLE runs DROP COLUMN chain_hop, DROP COLUMN chain_id;
DROP TABLE chains;
ALTER TABLE team_settings
    DROP CONSTRAINT team_settings_max_handovers_range,
    DROP COLUMN max_handovers,
    DROP COLUMN handovers;
