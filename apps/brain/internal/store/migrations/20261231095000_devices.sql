-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A computer (later a phone) a person linked to the team's app channel. The
-- row is made when they press Link in the browser, and becomes a linked
-- device when the app hands the pass back with the secret behind its
-- challenge. Signed out, it stays, to say who did it and when.
CREATE TABLE devices (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    team_id         uuid NOT NULL,
    channel_id      uuid NOT NULL,
    -- Whose it is: what is said on it is said as them.
    user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name            text NOT NULL,
    platform        text NOT NULL,
    app_version     text NOT NULL DEFAULT '',
    -- Waiting to be claimed: SHA-256 of the pass, and the app's challenge.
    pass_hash       bytea,
    challenge       bytea,
    pass_expires_at timestamptz,
    -- Linked: SHA-256 of the key, which the app alone holds.
    key_hash        bytea,
    -- Signed out: the same hash, which opens nothing. It is kept so the
    -- device can be told it was signed out rather than that it is unknown.
    spent_key_hash  bytea,
    created_at      timestamptz NOT NULL DEFAULT now(),
    linked_at       timestamptz,
    last_seen_at    timestamptz,
    signed_out_at   timestamptz,
    -- NULL on a signed-out device: its person left the team, or whoever
    -- signed it out is no longer a user.
    signed_out_by   uuid REFERENCES users (id) ON DELETE SET NULL,

    CONSTRAINT devices_channel_fkey FOREIGN KEY (channel_id, team_id)
        REFERENCES channels (id, team_id) ON DELETE CASCADE,
    CONSTRAINT devices_platform_known CHECK (platform IN ('macos', 'windows', 'linux', 'ios', 'android')),
    CONSTRAINT devices_name_length CHECK (char_length(name) BETWEEN 1 AND 200), -- names.Max
    CONSTRAINT devices_app_version_length CHECK (char_length(app_version) <= 40),
    -- Waiting, linked or signed out: exactly one of the three.
    CONSTRAINT devices_one_state CHECK (
        (num_nonnulls(pass_hash, challenge, pass_expires_at) = 3
            AND num_nonnulls(key_hash, spent_key_hash, linked_at, last_seen_at, signed_out_at, signed_out_by) = 0)
     OR (num_nonnulls(key_hash, linked_at, last_seen_at) = 3
            AND num_nonnulls(pass_hash, challenge, pass_expires_at, spent_key_hash, signed_out_at, signed_out_by) = 0)
     OR (num_nonnulls(spent_key_hash, linked_at, last_seen_at, signed_out_at) = 4
            AND num_nonnulls(pass_hash, challenge, pass_expires_at, key_hash) = 0))
);
CREATE UNIQUE INDEX devices_pass_key ON devices (pass_hash) WHERE pass_hash IS NOT NULL;
CREATE UNIQUE INDEX devices_key_key ON devices (key_hash) WHERE key_hash IS NOT NULL;
CREATE UNIQUE INDEX devices_spent_key ON devices (spent_key_hash) WHERE spent_key_hash IS NOT NULL;
CREATE INDEX devices_channel_idx ON devices (channel_id, linked_at DESC, id DESC);
CREATE INDEX devices_user_idx ON devices (user_id, team_id);

-- One app channel a team, as one dashboard. channels is a small table, so
-- the build holds its writers for no time worth a concurrent one.
CREATE UNIQUE INDEX channels_team_device_key ON channels (team_id) WHERE provider = 'device';

-- A chat read on its stream as it is written, so nothing is posted to it.
-- db.ReadLive is the same rule in Go; TestReadLiveIsOneRule holds the two
-- together.
CREATE FUNCTION read_live(provider text) RETURNS boolean
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$ SELECT provider IN ('dashboard', 'device') $$;

-- The top-level runs whose work a top-level run carries on, itself among them:
-- those of its chain, and those of each chain that handed it work while it was
-- at work already, which is no chain of its own. Such a hand-over names the
-- run it was sent to, or the next one, where that ended before it read it
-- (PassHandoversOn).
CREATE FUNCTION came_of(run uuid) RETURNS SETOF uuid
LANGUAGE sql STABLE AS $$
    WITH RECURSIVE came AS (
        SELECT r.id, r.chain_id FROM runs r WHERE r.id = run
        UNION
        SELECT b.id, b.chain_id
        FROM came
        CROSS JOIN LATERAL (
            SELECT came.chain_id AS id
            UNION ALL
            SELECT h.chain_id FROM handovers h WHERE h.run_id = came.id AND h.state IN ('steered', 'woken')
        ) chain
        JOIN runs b ON b.chain_id = chain.id AND b.parent_run_id IS NULL
    )
    SELECT id FROM came
$$;

-- The device a message was said on; NULL is every other way in. Its column
-- is new, so every row is NULL and there is nothing for the key to check.
ALTER TABLE messages
    ADD COLUMN device_id uuid,
    ADD CONSTRAINT messages_device_fkey FOREIGN KEY (device_id)
        REFERENCES devices (id) ON DELETE SET NULL NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE messages DROP COLUMN device_id;

-- The brain before this knows no such provider, so its channels go.
DELETE FROM channels WHERE provider = 'device';

DROP FUNCTION read_live(text);
DROP FUNCTION came_of(uuid);
DROP INDEX channels_team_device_key;
DROP TABLE devices;
