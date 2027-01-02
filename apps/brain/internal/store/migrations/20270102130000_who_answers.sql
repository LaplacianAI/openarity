-- An agent's question was answered by the person its run is for alone, and a
-- teammate's answer was put aside with nobody told. Now whoever may reach the
-- work that asked may answer, and is said with the question.

-- +goose Up
SET LOCAL lock_timeout = '3s';

-- Who may reach a run's work, as a level (access): its transcript's own, or,
-- of the one for whoever may use all that the agent holds, the most that it
-- holds, or that it was written with, asks for. Whoever may use what is of this level reaches it.
-- +goose StatementBegin
CREATE FUNCTION run_open_to(run uuid) RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT CASE
        WHEN root.transcript LIKE '%:for:everyone' THEN 'everyone'
        WHEN root.transcript LIKE '%:for:members' THEN 'members'
        WHEN 'admins' = ANY (held.levels) THEN 'admins'
        WHEN 'members' = ANY (held.levels) THEN 'members'
        ELSE 'everyone'
    END
    FROM runs r JOIN runs root ON root.id = r.root_run_id
    CROSS JOIN LATERAL (SELECT ARRAY(
        SELECT agent_holds(root.agent_id, root.hub, root.team_id)
        UNION SELECT l.level FROM transcript_levels l WHERE l.transcript = root.transcript) AS levels) held
    WHERE r.id = run
$$;
-- +goose StatementEnd

-- What someone is called in a conversation: as they last wrote there, else
-- their account's name; '' for nobody known.
-- +goose StatementBegin
CREATE FUNCTION named_in(conversation uuid, person uuid) RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT coalesce((
        SELECT speaker_name((SELECT m.sender_name FROM messages m
                             WHERE m.session_id = conversation AND m.user_id = person
                             ORDER BY m.received_at DESC LIMIT 1), u.name, u.issuer, u.subject)
        FROM users u WHERE u.id = person), '')
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION named_in(uuid, uuid);
DROP FUNCTION run_open_to(uuid);
