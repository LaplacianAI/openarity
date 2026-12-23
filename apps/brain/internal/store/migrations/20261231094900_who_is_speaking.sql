-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A name someone can be called by, or NULL. One that is only a number, whole
-- or masked, or that has a phone's worth of digits in it, is none: on some
-- platforms it is their phone's. db.IsName is the same rule in Go, and one
-- test holds both to the same names. The digits are the ones people write
-- numbers in; a name of ASCII alone, most of them, is read for its own only.
--
-- The conversation view asks it of every message of a chat, so it is one
-- expression with no pattern and no query in it: Postgres then folds it into
-- the read, where a call costs ten times more.
-- +goose StatementBegin
CREATE FUNCTION real_name(name text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN octet_length(name) = length(name) THEN
        CASE WHEN ltrim(name, '-0123456789+(). *') <> ''
              AND length(name) - length(translate(name, '0123456789', '')) < 7
             THEN name END
    ELSE
        CASE WHEN ltrim(translate(name, '0123456789٠١٢٣٤٥٦٧٨٩۰۱۲۳۴۵۶۷۸۹०१२३४५६७८९০১২৩৪৫৬৭৮৯੦੧੨੩੪੫੬੭੮੯૦૧૨૩૪૫૬૭૮૯୦୧୨୩୪୫୬୭୮୯௦௧௨௩௪௫௬௭௮௯౦౧౨౩౪౫౬౭౮౯೦೧೨೩೪೫೬೭೮೯൦൧൨൩൪൫൬൭൮൯๐๑๒๓๔๕๖๗๘๙０１２３４５６７８９', ''), '-+(). •·∙⋅*…') <> ''
              AND length(name) - length(translate(name, '0123456789٠١٢٣٤٥٦٧٨٩۰۱۲۳۴۵۶۷۸۹०१२३४५६७८९০১২৩৪৫৬৭৮৯੦੧੨੩੪੫੬੭੮੯૦૧૨૩૪૫૬૭૮૯୦୧୨୩୪୫୬୭୮୯௦௧௨௩௪௫௬௭௮௯౦౧౨౩౪౫౬౭౮౯೦೧೨೩೪೫೬೭೮೯൦൧൨൩൪൫൬൭൮൯๐๑๒๓๔๕๖๗๘๙０１２３４５６７８９', '')) < 7
             THEN name END
    END
$$;
-- +goose StatementEnd

-- The name an account has, or NULL. A guest let in with no name is called by
-- their address on the channel, which is in the subject after the channel's id
-- and a colon, and names nobody; 64 is what a name is cut to (CleanName).
-- +goose StatementBegin
CREATE FUNCTION account_name(name text, issuer text, subject text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN issuer = 'openarity:channel' AND name = rtrim(left(substr(subject, 38), 64)) THEN NULL
                ELSE real_name(name) END
$$;
-- +goose StatementEnd

-- A message with no name of its own is its writer's account's: Slack sends
-- none, so its messages were someone's. Never their email, which is an
-- address and not what anyone in the chat calls them.
CREATE OR REPLACE VIEW conversation AS
SELECT m.session_id, m.session_seq, m.received_at AS at,
       m.id AS message_id, m.user_id,
       NULL::uuid AS run_id, NULL::uuid AS agent_id, ''::text AS agent, ''::text AS kind,
       coalesce(real_name(m.sender_name), account_name(u.name, u.issuer, u.subject), '')::text AS who,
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

DROP FUNCTION account_name(text, text, text);
DROP FUNCTION real_name(text);
