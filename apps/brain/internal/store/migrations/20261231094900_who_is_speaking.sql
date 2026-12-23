-- +goose Up
SET LOCAL lock_timeout = '3s';

-- The first of these that is a name someone can be called by, '' for none. One
-- that is only a number, whole or masked, or that has a phone's worth of
-- digits in it, is none: on some platforms it is their phone's.
-- +goose StatementBegin
CREATE FUNCTION first_name(names text[]) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT coalesce((
        SELECT v.name FROM unnest(names) WITH ORDINALITY AS v(name, n)
        WHERE v.name !~ '^[-0-9+(). •·∙⋅*…]*$' AND length(regexp_replace(v.name, '[^0-9]', '', 'g')) < 7
        ORDER BY v.n LIMIT 1), '')
$$;
-- +goose StatementEnd

-- A message with no name of its own is its writer's account's: Slack sends
-- none, so its messages were someone's.
CREATE OR REPLACE VIEW conversation AS
SELECT m.session_id, m.session_seq, m.received_at AS at,
       m.id AS message_id, m.user_id,
       NULL::uuid AS run_id, NULL::uuid AS agent_id, ''::text AS agent, ''::text AS kind,
       coalesce(nullif(first_name(ARRAY[m.sender_name, u.name]), ''), u.email, '')::text AS who,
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

-- +goose Down
SET LOCAL lock_timeout = '3s';

CREATE OR REPLACE VIEW conversation AS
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

DROP FUNCTION first_name(text[]);
