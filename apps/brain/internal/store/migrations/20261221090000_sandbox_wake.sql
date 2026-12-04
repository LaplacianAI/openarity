-- +goose Up
SET LOCAL lock_timeout = '3s';

-- How to wake a sandboxd machine that its host pauses when idle: a URL the
-- brain POSTs to, and the key it sends, kept as the sandbox key is:
-- sandbox_wake_secret_id names teams/<team_id>/sandbox/<id>, fresh for every
-- key saved, and never the key itself. Both or neither, and only for
-- sandboxd: the hosted providers wake their own rooms.
ALTER TABLE team_settings
    ADD COLUMN sandbox_wake_url       text,
    ADD COLUMN sandbox_wake_secret_id uuid,
    ADD CONSTRAINT team_settings_sandbox_wake_pair CHECK (
        (sandbox_wake_url IS NULL) = (sandbox_wake_secret_id IS NULL)),
    ADD CONSTRAINT team_settings_sandbox_wake_sandboxd_only CHECK (
        sandbox_wake_url IS NULL OR sandbox_provider = 'sandboxd');

-- The replaced and deleted wake keys are tombstoned as the sandbox key is,
-- under the same path prefix, by the same triggers.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION team_settings_record_replaced_secret() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO deleted_secrets (path, team_id)
    SELECT 'teams/' || o.team_id || '/search/' || o.search_secret_id, o.team_id
    FROM old_rows o JOIN new_rows n USING (team_id)
    WHERE o.search_secret_id IS NOT NULL
      AND o.search_secret_id IS DISTINCT FROM n.search_secret_id
    UNION ALL
    SELECT 'teams/' || o.team_id || '/sandbox/' || o.sandbox_secret_id, o.team_id
    FROM old_rows o JOIN new_rows n USING (team_id)
    WHERE o.sandbox_secret_id IS NOT NULL
      AND o.sandbox_secret_id IS DISTINCT FROM n.sandbox_secret_id
    UNION ALL
    SELECT 'teams/' || o.team_id || '/sandbox/' || o.sandbox_wake_secret_id, o.team_id
    FROM old_rows o JOIN new_rows n USING (team_id)
    WHERE o.sandbox_wake_secret_id IS NOT NULL
      AND o.sandbox_wake_secret_id IS DISTINCT FROM n.sandbox_wake_secret_id
    UNION ALL
    SELECT 'teams/' || o.team_id || '/browser/' || o.browser_secret_id, o.team_id
    FROM old_rows o JOIN new_rows n USING (team_id)
    WHERE o.browser_secret_id IS NOT NULL
      AND o.browser_secret_id IS DISTINCT FROM n.browser_secret_id
    ON CONFLICT (path) DO NOTHING;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION team_settings_record_deleted_secret() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO deleted_secrets (path, team_id)
    SELECT 'teams/' || team_id || '/search/' || search_secret_id, team_id
    FROM deleted_rows
    WHERE search_secret_id IS NOT NULL
    UNION ALL
    SELECT 'teams/' || team_id || '/sandbox/' || sandbox_secret_id, team_id
    FROM deleted_rows
    WHERE sandbox_secret_id IS NOT NULL
    UNION ALL
    SELECT 'teams/' || team_id || '/sandbox/' || sandbox_wake_secret_id, team_id
    FROM deleted_rows
    WHERE sandbox_wake_secret_id IS NOT NULL
    UNION ALL
    SELECT 'teams/' || team_id || '/browser/' || browser_secret_id, team_id
    FROM deleted_rows
    WHERE browser_secret_id IS NOT NULL
    ON CONFLICT (path) DO NOTHING;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION team_settings_record_replaced_secret() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO deleted_secrets (path, team_id)
    SELECT 'teams/' || o.team_id || '/search/' || o.search_secret_id, o.team_id
    FROM old_rows o JOIN new_rows n USING (team_id)
    WHERE o.search_secret_id IS NOT NULL
      AND o.search_secret_id IS DISTINCT FROM n.search_secret_id
    UNION ALL
    SELECT 'teams/' || o.team_id || '/sandbox/' || o.sandbox_secret_id, o.team_id
    FROM old_rows o JOIN new_rows n USING (team_id)
    WHERE o.sandbox_secret_id IS NOT NULL
      AND o.sandbox_secret_id IS DISTINCT FROM n.sandbox_secret_id
    UNION ALL
    SELECT 'teams/' || o.team_id || '/browser/' || o.browser_secret_id, o.team_id
    FROM old_rows o JOIN new_rows n USING (team_id)
    WHERE o.browser_secret_id IS NOT NULL
      AND o.browser_secret_id IS DISTINCT FROM n.browser_secret_id
    ON CONFLICT (path) DO NOTHING;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION team_settings_record_deleted_secret() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO deleted_secrets (path, team_id)
    SELECT 'teams/' || team_id || '/search/' || search_secret_id, team_id
    FROM deleted_rows
    WHERE search_secret_id IS NOT NULL
    UNION ALL
    SELECT 'teams/' || team_id || '/sandbox/' || sandbox_secret_id, team_id
    FROM deleted_rows
    WHERE sandbox_secret_id IS NOT NULL
    UNION ALL
    SELECT 'teams/' || team_id || '/browser/' || browser_secret_id, team_id
    FROM deleted_rows
    WHERE browser_secret_id IS NOT NULL
    ON CONFLICT (path) DO NOTHING;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- A wake key saved since is tombstoned before its column goes, so rolling back
-- never leaves one nothing names.
INSERT INTO deleted_secrets (path, team_id)
SELECT 'teams/' || team_id || '/sandbox/' || sandbox_wake_secret_id, team_id
FROM team_settings WHERE sandbox_wake_secret_id IS NOT NULL
ON CONFLICT (path) DO NOTHING;

ALTER TABLE team_settings
    DROP CONSTRAINT team_settings_sandbox_wake_sandboxd_only,
    DROP CONSTRAINT team_settings_sandbox_wake_pair,
    DROP COLUMN sandbox_wake_secret_id,
    DROP COLUMN sandbox_wake_url;
