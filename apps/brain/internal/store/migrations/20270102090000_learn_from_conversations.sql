-- +goose Up
SET LOCAL lock_timeout = '3s';

-- Agents learn from finished conversations: each is read once it has been
-- quiet a while, and the facts found in it wait for a person. Off until an
-- admin turns it on, as it reads private chats. since is when it last went
-- on, or memory did with it, and nothing said before that is ever read; nor,
-- in a private chat, before people's own memory last went on.
ALTER TABLE team_settings
    ADD COLUMN memory_learn       boolean NOT NULL DEFAULT false,
    ADD COLUMN memory_learn_since timestamptz,
    ADD COLUMN memory_user_since  timestamptz,
    ADD CONSTRAINT team_settings_memory_learn CHECK (NOT memory_learn OR memory_learn_since IS NOT NULL);

-- A person's own switch, for their private chats. since is when they joined,
-- last turned it back on, or last changed role, as a guest's chats are not
-- read: what they said before is not read either. now() is one value for the
-- rows already there, so none is rewritten.
ALTER TABLE team_members
    ADD COLUMN memory_learn       boolean NOT NULL DEFAULT true,
    ADD COLUMN memory_learn_since timestamptz NOT NULL DEFAULT now();

-- How far each conversation was read, in its own numbering, and how often
-- reading what comes next has failed. It goes with the conversation.
CREATE TABLE session_readings (
    session_id uuid PRIMARY KEY REFERENCES sessions (id) ON DELETE CASCADE,
    team_id    uuid NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    read_to    bigint NOT NULL DEFAULT 0,
    tries      integer NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT session_readings_read_to CHECK (read_to >= 0),
    CONSTRAINT session_readings_tries CHECK (tries >= 0)
);
CREATE INDEX session_readings_team ON session_readings (team_id);

-- A fact found by reading is a memory request like any other, from no run.
-- One from a private chat names the person in user_id, whosever memory it
-- would be, and is theirs alone to see until they share it; one from a group
-- chat names nobody. It is unsorted rather than queued until the memory job
-- has it, so a brain from before this, which would keep it with nobody asked,
-- leaves it alone. Then it is held while it is only a guess, waits for its
-- person, or was declined by them, and is not suggested again.
--   said_at     when it was said, so a repeat on another day is told from one
--               on the same day
--   guessed     read into one request rather than said outright
--   same_as     the request it says the same as, so repeats can be counted
--   changes     the memory it would replace; gone, the fact is new
ALTER TABLE memory_requests
    ADD COLUMN source      text NOT NULL DEFAULT 'run',
    ADD COLUMN said_at     timestamptz,
    ADD COLUMN guessed     boolean NOT NULL DEFAULT false,
    ADD COLUMN valid_until date,
    ADD COLUMN same_as     uuid,
    ADD COLUMN changes     uuid,
    DROP CONSTRAINT memory_requests_status,
    ADD CONSTRAINT memory_requests_status CHECK (status IN
        ('queued', 'kept', 'proposed', 'duplicate', 'refused', 'unsorted', 'held', 'waiting', 'declined')) NOT VALID,
    DROP CONSTRAINT memory_requests_finished,
    ADD CONSTRAINT memory_requests_finished CHECK ((status IN ('queued', 'unsorted')) = (finished_at IS NULL)) NOT VALID,
    ADD CONSTRAINT memory_requests_source CHECK (source IN ('run', 'extractor')) NOT VALID,
    ADD CONSTRAINT memory_requests_found CHECK (
        CASE source
            WHEN 'extractor' THEN run_id IS NULL AND said_at IS NOT NULL AND scope <> 'about' AND status <> 'queued'
                AND (scope <> 'user' OR user_id IS NOT NULL) AND (status NOT IN ('waiting', 'declined') OR user_id IS NOT NULL)
            ELSE status NOT IN ('unsorted', 'held', 'waiting', 'declined') AND same_as IS NULL AND changes IS NULL
        END) NOT VALID,
    ADD CONSTRAINT memory_requests_same_as FOREIGN KEY (same_as) REFERENCES memory_requests (id) ON DELETE SET NULL NOT VALID,
    ADD CONSTRAINT memory_requests_changes FOREIGN KEY (changes) REFERENCES memories (id) ON DELETE SET NULL NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- A found fact cannot be told from a run's without these columns, so the
-- ones nobody has answered go. What was kept or proposed from one stays.
DELETE FROM memory_requests WHERE source = 'extractor';
ALTER TABLE memory_requests
    DROP CONSTRAINT memory_requests_changes,
    DROP CONSTRAINT memory_requests_same_as,
    DROP CONSTRAINT memory_requests_found,
    DROP CONSTRAINT memory_requests_source,
    DROP CONSTRAINT memory_requests_status,
    DROP CONSTRAINT memory_requests_finished,
    ADD CONSTRAINT memory_requests_status CHECK (status IN ('queued', 'kept', 'proposed', 'duplicate', 'refused')) NOT VALID,
    ADD CONSTRAINT memory_requests_finished CHECK ((status = 'queued') = (finished_at IS NULL)) NOT VALID,
    DROP COLUMN changes,
    DROP COLUMN same_as,
    DROP COLUMN valid_until,
    DROP COLUMN guessed,
    DROP COLUMN said_at,
    DROP COLUMN source;
DROP TABLE session_readings;
ALTER TABLE team_members DROP COLUMN memory_learn_since, DROP COLUMN memory_learn;
ALTER TABLE team_settings
    DROP CONSTRAINT team_settings_memory_learn,
    DROP COLUMN memory_user_since,
    DROP COLUMN memory_learn_since,
    DROP COLUMN memory_learn;
