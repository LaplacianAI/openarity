-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A name someone can be called by, or NULL. One that is only a number, whole
-- or masked, or that has a phone's worth of digits in it, is none: on some
-- platforms it is their phone's. Nor is one with an email address in it.
-- db.IsName is the same rule in Go, and one test holds both to the same
-- names, a number in every script among them.
--
-- The conversation view asks it of every message of a chat, so it is one
-- expression, which Postgres folds into the read where a call costs ten times
-- more, and a name of ASCII alone is read with no pattern. The ranges are
-- every digit there is (Unicode's Nd) past ASCII.
-- +goose StatementBegin
CREATE FUNCTION real_name(name text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE
        WHEN strpos(name, '@') > 0 AND name ~ '[^ @]@[^ @]+\.[^ @]' THEN NULL
        WHEN octet_length(name) = length(name) THEN
            CASE WHEN ltrim(name, '-0123456789+(). *') <> ''
                  AND length(name) - length(translate(name, '0123456789', '')) < 7
                 THEN name END
        WHEN name !~ '[0-9\u0660-\u0669\u06F0-\u06F9\u07C0-\u07C9\u0966-\u096F\u09E6-\u09EF\u0A66-\u0A6F\u0AE6-\u0AEF\u0B66-\u0B6F\u0BE6-\u0BEF\u0C66-\u0C6F\u0CE6-\u0CEF\u0D66-\u0D6F\u0DE6-\u0DEF\u0E50-\u0E59\u0ED0-\u0ED9\u0F20-\u0F29\u1040-\u1049\u1090-\u1099\u17E0-\u17E9\u1810-\u1819\u1946-\u194F\u19D0-\u19D9\u1A80-\u1A89\u1A90-\u1A99\u1B50-\u1B59\u1BB0-\u1BB9\u1C40-\u1C49\u1C50-\u1C59\uA620-\uA629\uA8D0-\uA8D9\uA900-\uA909\uA9D0-\uA9D9\uA9F0-\uA9F9\uAA50-\uAA59\uABF0-\uABF9\uFF10-\uFF19\U000104A0-\U000104A9\U00010D30-\U00010D39\U00010D40-\U00010D49\U00011066-\U0001106F\U000110F0-\U000110F9\U00011136-\U0001113F\U000111D0-\U000111D9\U000112F0-\U000112F9\U00011450-\U00011459\U000114D0-\U000114D9\U00011650-\U00011659\U000116C0-\U000116C9\U000116D0-\U000116E3\U00011730-\U00011739\U000118E0-\U000118E9\U00011950-\U00011959\U00011BF0-\U00011BF9\U00011C50-\U00011C59\U00011D50-\U00011D59\U00011DA0-\U00011DA9\U00011DE0-\U00011DE9\U00011F50-\U00011F59\U00016130-\U00016139\U00016A60-\U00016A69\U00016AC0-\U00016AC9\U00016B50-\U00016B59\U00016D70-\U00016D79\U0001CCF0-\U0001CCF9\U0001D7CE-\U0001D7FF\U0001E140-\U0001E149\U0001E2F0-\U0001E2F9\U0001E4F0-\U0001E4F9\U0001E5F1-\U0001E5FA\U0001E950-\U0001E959\U0001FBF0-\U0001FBF9]' THEN
            CASE WHEN ltrim(name, '-+(). •·∙⋅*…') <> '' THEN name END
        WHEN regexp_replace(name, '[-+(). •·∙⋅*…0-9\u0660-\u0669\u06F0-\u06F9\u07C0-\u07C9\u0966-\u096F\u09E6-\u09EF\u0A66-\u0A6F\u0AE6-\u0AEF\u0B66-\u0B6F\u0BE6-\u0BEF\u0C66-\u0C6F\u0CE6-\u0CEF\u0D66-\u0D6F\u0DE6-\u0DEF\u0E50-\u0E59\u0ED0-\u0ED9\u0F20-\u0F29\u1040-\u1049\u1090-\u1099\u17E0-\u17E9\u1810-\u1819\u1946-\u194F\u19D0-\u19D9\u1A80-\u1A89\u1A90-\u1A99\u1B50-\u1B59\u1BB0-\u1BB9\u1C40-\u1C49\u1C50-\u1C59\uA620-\uA629\uA8D0-\uA8D9\uA900-\uA909\uA9D0-\uA9D9\uA9F0-\uA9F9\uAA50-\uAA59\uABF0-\uABF9\uFF10-\uFF19\U000104A0-\U000104A9\U00010D30-\U00010D39\U00010D40-\U00010D49\U00011066-\U0001106F\U000110F0-\U000110F9\U00011136-\U0001113F\U000111D0-\U000111D9\U000112F0-\U000112F9\U00011450-\U00011459\U000114D0-\U000114D9\U00011650-\U00011659\U000116C0-\U000116C9\U000116D0-\U000116E3\U00011730-\U00011739\U000118E0-\U000118E9\U00011950-\U00011959\U00011BF0-\U00011BF9\U00011C50-\U00011C59\U00011D50-\U00011D59\U00011DA0-\U00011DA9\U00011DE0-\U00011DE9\U00011F50-\U00011F59\U00016130-\U00016139\U00016A60-\U00016A69\U00016AC0-\U00016AC9\U00016B50-\U00016B59\U00016D70-\U00016D79\U0001CCF0-\U0001CCF9\U0001D7CE-\U0001D7FF\U0001E140-\U0001E149\U0001E2F0-\U0001E2F9\U0001E4F0-\U0001E4F9\U0001E5F1-\U0001E5FA\U0001E950-\U0001E959\U0001FBF0-\U0001FBF9]', '', 'g') <> ''
         AND length(regexp_replace(name, '[^0-9\u0660-\u0669\u06F0-\u06F9\u07C0-\u07C9\u0966-\u096F\u09E6-\u09EF\u0A66-\u0A6F\u0AE6-\u0AEF\u0B66-\u0B6F\u0BE6-\u0BEF\u0C66-\u0C6F\u0CE6-\u0CEF\u0D66-\u0D6F\u0DE6-\u0DEF\u0E50-\u0E59\u0ED0-\u0ED9\u0F20-\u0F29\u1040-\u1049\u1090-\u1099\u17E0-\u17E9\u1810-\u1819\u1946-\u194F\u19D0-\u19D9\u1A80-\u1A89\u1A90-\u1A99\u1B50-\u1B59\u1BB0-\u1BB9\u1C40-\u1C49\u1C50-\u1C59\uA620-\uA629\uA8D0-\uA8D9\uA900-\uA909\uA9D0-\uA9D9\uA9F0-\uA9F9\uAA50-\uAA59\uABF0-\uABF9\uFF10-\uFF19\U000104A0-\U000104A9\U00010D30-\U00010D39\U00010D40-\U00010D49\U00011066-\U0001106F\U000110F0-\U000110F9\U00011136-\U0001113F\U000111D0-\U000111D9\U000112F0-\U000112F9\U00011450-\U00011459\U000114D0-\U000114D9\U00011650-\U00011659\U000116C0-\U000116C9\U000116D0-\U000116E3\U00011730-\U00011739\U000118E0-\U000118E9\U00011950-\U00011959\U00011BF0-\U00011BF9\U00011C50-\U00011C59\U00011D50-\U00011D59\U00011DA0-\U00011DA9\U00011DE0-\U00011DE9\U00011F50-\U00011F59\U00016130-\U00016139\U00016A60-\U00016A69\U00016AC0-\U00016AC9\U00016B50-\U00016B59\U00016D70-\U00016D79\U0001CCF0-\U0001CCF9\U0001D7CE-\U0001D7FF\U0001E140-\U0001E149\U0001E2F0-\U0001E2F9\U0001E4F0-\U0001E4F9\U0001E5F1-\U0001E5FA\U0001E950-\U0001E959\U0001FBF0-\U0001FBF9]', '', 'g')) < 7
            THEN name
    END
$$;
-- +goose StatementEnd

-- What someone whose address is ref is called by name, or NULL: their address
-- names nobody, given for a name. One that reads as a name, as a custom
-- channel's may ("priya"), is kept: an id has a digit or an @ in it, or is all
-- capitals, as some of Slack's are. 64 is what a name is cut to (CleanName).
-- db.NameOf is the same in Go.
-- +goose StatementBegin
CREATE FUNCTION name_of(name text, ref text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN name = rtrim(left(ref, 64)) AND name ~ '[0-9@]|^[A-Z]+$' THEN NULL
                ELSE real_name(name) END
$$;
-- +goose StatementEnd

-- The name an account has, or NULL. A guest's address is in the subject,
-- after the channel's id and a colon, and is their name when nobody gave one.
-- +goose StatementBegin
CREATE FUNCTION account_name(name text, issuer text, subject text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT name_of(name, CASE WHEN issuer = 'openarity:channel' THEN substr(subject, 38) END)
$$;
-- +goose StatementEnd

-- Who wrote a message: the name it was sent with, else their account's, '' for
-- someone nobody knows the name of. The dashboard sends the email or the
-- sign-in id its account has, and neither is a name.
-- +goose StatementBegin
CREATE FUNCTION speaker_name(sent text, name text, issuer text, subject text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT coalesce(CASE WHEN sent IS DISTINCT FROM subject THEN account_name(sent, issuer, subject) END,
                    account_name(name, issuer, subject), '')
$$;
-- +goose StatementEnd

-- A message with no name of its own is its writer's account's: Slack sends
-- none, so its messages were someone's. Never their email, which is an
-- address and not what anyone in the chat calls them.
CREATE OR REPLACE VIEW conversation AS
SELECT m.session_id, m.session_seq, m.received_at AS at,
       m.id AS message_id, m.user_id,
       NULL::uuid AS run_id, NULL::uuid AS agent_id, ''::text AS agent, ''::text AS kind,
       speaker_name(m.sender_name, u.name, u.issuer, u.subject)::text AS who,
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

DROP FUNCTION speaker_name(text, text, text, text);
DROP FUNCTION account_name(text, text, text);
DROP FUNCTION name_of(text, text);
DROP FUNCTION real_name(text);
