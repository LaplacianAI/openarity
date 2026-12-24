-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A sign-in id given for a name is none, one longer than a name is kept with
-- too: the message holds what it was cut to (CleanName, 64 characters), which
-- was compared with the whole of it.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION speaker_name(sent text, name text, issuer text, subject text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT coalesce(CASE WHEN sent IS DISTINCT FROM rtrim(left(subject, 64)) THEN account_name(sent, issuer, subject) END,
                    account_name(name, issuer, subject), '')
$$;
-- +goose StatementEnd

-- Asks a week old are deleted (ForgetAsks), found by this.
CREATE INDEX asked_people_asked_idx ON asked_people (asked_at);

-- +goose Down
SET LOCAL lock_timeout = '3s';
DROP INDEX asked_people_asked_idx;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION speaker_name(sent text, name text, issuer text, subject text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT coalesce(CASE WHEN sent IS DISTINCT FROM subject THEN account_name(sent, issuer, subject) END,
                    account_name(name, issuer, subject), '')
$$;
-- +goose StatementEnd
