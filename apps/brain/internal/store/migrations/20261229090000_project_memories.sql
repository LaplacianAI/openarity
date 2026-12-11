-- +goose Up
SET LOCAL lock_timeout = '3s';

-- Memories are searched (memory M3). An agent's and the team's are nodes in
-- the team's graph, as agents, tools and skills are, so the outbox names them
-- too. A person's and a conversation's never enter the graph, which a run's
-- search reads: the same drain embeds them into memory_embeddings instead,
-- and only a run for that person or conversation reads them there.
ALTER TABLE graph_outbox DROP CONSTRAINT graph_outbox_entity_known;
ALTER TABLE graph_outbox ADD CONSTRAINT graph_outbox_entity_known CHECK (entity IN
    ('team', 'agent', 'mcp_server', 'mcp_tool', 'skill', 'memory'));

-- One vector a memory, for the model that made it. The fingerprint is the
-- graph's: a vector is made again only when the text or the model changes.
-- It has no team of its own, so whatever reads it joins memories for one.
CREATE TABLE memory_embeddings (
    memory_id      uuid PRIMARY KEY REFERENCES memories (id) ON DELETE CASCADE,
    model          text NOT NULL,
    content_sha256 bytea NOT NULL,
    embedding      real[] NOT NULL
);

-- An update names a memory only when what is projected changed: its text,
-- flags, status, or where it lives (scope, and which agent). A prompt
-- touches used_at on every run, and a moved sender carries user_id: neither
-- changes a node or a vector, so neither is a change to drain. Postgres
-- refuses a column list on a trigger with transition tables, so the filter
-- is a function of its own rather than graph_outbox_enqueue.
-- +goose StatementBegin
CREATE FUNCTION graph_outbox_enqueue_memory_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO graph_outbox (team_id, entity, entity_id)
    SELECT DISTINCT n.team_id, 'memory', n.id
    FROM new_rows n JOIN old_rows o ON o.id = n.id
    WHERE (n.text, n.always, n.valid_until, n.status, n.scope, n.agent_id)
        IS DISTINCT FROM (o.text, o.always, o.valid_until, o.status, o.scope, o.agent_id);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER memories_graph_outbox_insert AFTER INSERT ON memories
    REFERENCING NEW TABLE AS changed_rows FOR EACH STATEMENT
    EXECUTE FUNCTION graph_outbox_enqueue('memory');
CREATE TRIGGER memories_graph_outbox_update AFTER UPDATE ON memories
    REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows FOR EACH STATEMENT
    EXECUTE FUNCTION graph_outbox_enqueue_memory_update();
-- A deleted agent's memories go with it, by cascade, and this names each.
CREATE TRIGGER memories_graph_outbox_delete AFTER DELETE ON memories
    REFERENCING OLD TABLE AS changed_rows FOR EACH STATEMENT
    EXECUTE FUNCTION graph_outbox_enqueue('memory');

-- The memories kept before this have no outbox row: name every active one
-- once. The projector reads current state, so a name drained twice is
-- harmless.
INSERT INTO graph_outbox (team_id, entity, entity_id)
SELECT team_id, 'memory', id FROM memories WHERE status = 'active';

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- FalkorDB is not Postgres: the Memory nodes stay in each team's graph, and
-- the map before this one would draw them. Run `brain graph rebuild` after
-- rolling back.
DROP TRIGGER memories_graph_outbox_delete ON memories;
DROP TRIGGER memories_graph_outbox_update ON memories;
DROP TRIGGER memories_graph_outbox_insert ON memories;
DROP FUNCTION graph_outbox_enqueue_memory_update();

DROP TABLE memory_embeddings;

DELETE FROM graph_outbox WHERE entity = 'memory';
ALTER TABLE graph_outbox DROP CONSTRAINT graph_outbox_entity_known;
ALTER TABLE graph_outbox ADD CONSTRAINT graph_outbox_entity_known CHECK (entity IN
    ('team', 'agent', 'mcp_server', 'mcp_tool', 'skill'));
