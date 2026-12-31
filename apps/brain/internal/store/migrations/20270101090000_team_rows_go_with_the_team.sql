-- +goose Up
SET LOCAL lock_timeout = '3s';

-- An agent's grants and a channel's bots go with their team by a key of
-- their own, not only with the agent or the channel.
--
-- Postgres runs a delete's cascades in the order of their triggers' names,
-- which end in an OID compared as text: 100022 comes before 99988, and a
-- restored dump makes them in another order. It is not the order the tables
-- were created in, as 20260921141821 says. A team's delete could then take a
-- server, or an agent, before the row that holds it, and be refused each
-- time the purge tried. With these keys the rows go in the delete's first
-- step, before any key is checked.
--
-- team_id is already right on every row, held by the composite keys. NOT
-- VALID, and proven in the next migration.
ALTER TABLE agent_mcp_servers
    ADD CONSTRAINT agent_mcp_servers_team_fkey FOREIGN KEY (team_id)
        REFERENCES teams (id) ON DELETE CASCADE NOT VALID;
ALTER TABLE agent_skills
    ADD CONSTRAINT agent_skills_team_fkey FOREIGN KEY (team_id)
        REFERENCES teams (id) ON DELETE CASCADE NOT VALID;
ALTER TABLE bots
    ADD CONSTRAINT bots_team_fkey FOREIGN KEY (team_id)
        REFERENCES teams (id) ON DELETE CASCADE NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';
ALTER TABLE bots DROP CONSTRAINT bots_team_fkey;
ALTER TABLE agent_skills DROP CONSTRAINT agent_skills_team_fkey;
ALTER TABLE agent_mcp_servers DROP CONSTRAINT agent_mcp_servers_team_fkey;
