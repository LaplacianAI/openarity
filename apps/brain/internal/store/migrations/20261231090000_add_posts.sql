-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A post is what an agent said to the people in a conversation: a reply
-- while it worked, a block it showed, a question it asked, a file it sent,
-- or its answer. Each is written with the run event it came from, in the same
-- transaction, and carries that event's number, so posts and messages share
-- the session's one order without the counter moving twice.
--
-- People's words stay in messages. Most readers of messages mean "what a
-- person said" (which message a reply threads under, whether an outsider
-- spoke, whether a person wrote again), and a post there would be wrong for
-- each of them. What means the whole conversation reads the view below.
--
-- What the brain says on its own (an apology, a notice, an approval prompt)
-- is no post, and nor is a delegate's answer: that is its parent's input.
CREATE TABLE posts (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id  uuid NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    session_seq bigint NOT NULL,
    run_id      uuid NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    event_seq   integer NOT NULL,
    -- The agent, while it exists; its name as it was when it spoke, after.
    agent_id    uuid REFERENCES agents(id) ON DELETE SET NULL,
    agent_name  text NOT NULL,
    kind        text NOT NULL,
    text        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT posts_kind_known CHECK (kind IN ('said', 'show', 'asked', 'file', 'answer'))
);

-- One post per event, so a retried write is one row; and one per place in
-- the session's order, which pages back through it.
CREATE UNIQUE INDEX posts_run_event_key ON posts (run_id, event_seq);
CREATE UNIQUE INDEX posts_session_seq_key ON posts (session_id, session_seq);

-- conversation is what was said in a session, by people and by agents, in
-- the session's order. A message that answers a request (a tap, a vote) is
-- not something said, and is left out as every read of the conversation
-- leaves it out. agent is the speaking agent's name, and empty for a person;
-- agent_id is that agent while it exists.
CREATE VIEW conversation AS
SELECT m.session_id, m.session_seq, m.received_at AS at,
       m.id AS message_id, m.user_id,
       NULL::uuid AS run_id, NULL::uuid AS agent_id, ''::text AS agent, ''::text AS kind,
       coalesce(nullif(m.sender_name, ''), u.email, '')::text AS who,
       m.text, m.mentions
FROM messages m
LEFT JOIN users u ON u.id = m.user_id
WHERE NOT m.answer
UNION ALL
SELECT p.session_id, p.session_seq, p.created_at,
       NULL::uuid, NULL::uuid,
       p.run_id, p.agent_id, p.agent_name, p.kind,
       p.agent_name,
       p.text, '[]'::jsonb
FROM posts p;

-- A post keeps the agent's id until the agent goes: an index, so the
-- agent's delete finds its posts without reading them all.
CREATE INDEX posts_agent_idx ON posts (agent_id) WHERE agent_id IS NOT NULL;

-- What agents said before this step is recovered by the migration after
-- this one, in batches outside this transaction.

-- +goose Down
SET LOCAL lock_timeout = '3s';

DROP VIEW conversation;
DROP TABLE posts;
