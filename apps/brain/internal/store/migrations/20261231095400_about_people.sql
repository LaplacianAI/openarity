-- +goose Up
SET LOCAL lock_timeout = '3s';

-- What agents learn of someone in a chat, from what is said there: a memory
-- whose owner is that person in that one chat (chat_people), so no query can
-- read it from another. It goes with them: 90 days after they leave, and with
-- the chat, its channel and the team. It is in the list of who is there with
-- them, so it is never always.
ALTER TABLE memories
    ADD COLUMN person_id uuid,
    DROP CONSTRAINT memories_scope,
    ADD CONSTRAINT memories_scope CHECK (scope IN ('agent', 'team', 'conversation', 'user', 'about')) NOT VALID,
    DROP CONSTRAINT memories_owner,
    ADD CONSTRAINT memories_owner CHECK (
        (scope = 'agent'        AND agent_id IS NOT NULL   AND session_id IS NULL AND user_id IS NULL AND person_id IS NULL) OR
        (scope = 'team'         AND agent_id IS NULL       AND session_id IS NULL AND user_id IS NULL AND person_id IS NULL) OR
        (scope = 'conversation' AND session_id IS NOT NULL AND agent_id IS NULL   AND user_id IS NULL AND person_id IS NULL) OR
        (scope = 'user'         AND user_id IS NOT NULL    AND agent_id IS NULL   AND session_id IS NULL AND person_id IS NULL) OR
        (scope = 'about'        AND person_id IS NOT NULL  AND agent_id IS NULL   AND session_id IS NULL AND user_id IS NULL
                                AND NOT always)) NOT VALID,
    ADD CONSTRAINT memories_person FOREIGN KEY (person_id) REFERENCES chat_people (id) ON DELETE CASCADE NOT VALID;
CREATE INDEX memories_person_idx ON memories (person_id, created_at DESC, id DESC) WHERE person_id IS NOT NULL;

ALTER TABLE memory_requests
    ADD COLUMN person_id uuid,
    DROP CONSTRAINT memory_requests_scope,
    ADD CONSTRAINT memory_requests_scope CHECK (scope IN ('agent', 'team', 'conversation', 'user', 'about')) NOT VALID,
    ADD CONSTRAINT memory_requests_about CHECK ((scope = 'about') = (person_id IS NOT NULL)) NOT VALID,
    ADD CONSTRAINT memory_requests_person FOREIGN KEY (person_id) REFERENCES chat_people (id) ON DELETE CASCADE NOT VALID;
CREATE INDEX memory_requests_person_idx ON memory_requests (person_id) WHERE person_id IS NOT NULL;

-- +goose Down
SET LOCAL lock_timeout = '3s';
DELETE FROM memory_requests WHERE scope = 'about';
DELETE FROM memories WHERE scope = 'about';
ALTER TABLE memory_requests
    DROP CONSTRAINT memory_requests_about,
    DROP CONSTRAINT memory_requests_scope,
    DROP COLUMN person_id,
    ADD CONSTRAINT memory_requests_scope CHECK (scope IN ('agent', 'team', 'conversation', 'user')) NOT VALID;
ALTER TABLE memories
    DROP CONSTRAINT memories_owner,
    DROP CONSTRAINT memories_scope,
    DROP COLUMN person_id,
    ADD CONSTRAINT memories_scope CHECK (scope IN ('agent', 'team', 'conversation', 'user')) NOT VALID,
    ADD CONSTRAINT memories_owner CHECK (
        (scope = 'agent'        AND agent_id IS NOT NULL   AND session_id IS NULL AND user_id IS NULL) OR
        (scope = 'team'         AND agent_id IS NULL       AND session_id IS NULL AND user_id IS NULL) OR
        (scope = 'conversation' AND session_id IS NOT NULL AND agent_id IS NULL   AND user_id IS NULL) OR
        (scope = 'user'         AND user_id IS NOT NULL    AND agent_id IS NULL   AND session_id IS NULL)) NOT VALID;
