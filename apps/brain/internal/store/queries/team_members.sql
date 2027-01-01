-- name: ListUserTeams :many
SELECT t.id, t.name, tm.role
FROM team_members tm
JOIN teams t ON t.id = tm.team_id
WHERE tm.user_id = $1
AND t.deleted_at IS NULL
ORDER BY t.name;

-- name: AddTeamMember :one
INSERT INTO team_members (team_id, user_id, role)
VALUES ($1, $2, $3)
RETURNING *;

-- name: RemoveTeamMember :exec
DELETE FROM team_members WHERE team_id = $1 AND user_id = $2;

-- name: ListTeamMembers :many
SELECT u.id, u.subject, u.email, tm.role, u.name, (u.issuer = 'openarity:channel')::bool AS channel_user
FROM team_members tm
JOIN users u ON u.id = tm.user_id
WHERE tm.team_id = sqlc.arg('team_id')
  AND (NOT sqlc.arg('use_cursor')::bool
       OR (u.subject, u.id) > (sqlc.arg('after_subject')::text, sqlc.arg('after_id')::uuid))
ORDER BY u.subject, u.id
LIMIT sqlc.arg('page_size');

-- FindTeamMember answers a question about somebody other than the caller,
-- whose own memberships are already on the request. Approving a channel sender
-- needs it: the person being named has to be in the channel's team, or the
-- approval grants them a voice in a team they do not belong to.
-- name: FindTeamMember :one
SELECT role FROM team_members WHERE team_id = $1 AND user_id = $2;

-- name: ShareTeamMember :one
-- A membership held until the transaction ends, so a write for the member
-- lands before their removal or not at all.
SELECT role FROM team_members WHERE team_id = $1 AND user_id = $2 FOR SHARE;

-- HoldTeamMember holds a membership alone until the transaction ends: a
-- person's facts all deleted at once wait out any being settled, which shares
-- it, rather than meet it row by row.
-- name: HoldTeamMember :exec
SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2 FOR UPDATE;

-- KeyShareTeam holds a team against a lock of its own: a write that may meet
-- a role change takes it first, as a role change takes the team first.
-- name: KeyShareTeam :exec
SELECT id FROM teams WHERE id = $1 FOR KEY SHARE;

-- LockTeamMembership serialises changes to one team's roles: demoting the
-- last admin is refused by counting the admins, and two demotions counted at
-- once would each see the other still there.
-- name: LockTeamMembership :exec
SELECT 1 FROM teams WHERE id = $1 FOR UPDATE;

-- name: FindTeamMemberUser :one
SELECT tm.role, (u.issuer = 'openarity:channel')::bool AS channel_user
FROM team_members tm
JOIN users u ON u.id = tm.user_id
WHERE tm.team_id = $1 AND tm.user_id = $2;

-- name: CountTeamAdmins :one
SELECT count(*) FROM team_members WHERE team_id = $1 AND role = 'admin';

-- A guest's private chats are not read for what to remember, so one who is a
-- guest no more has them read from now on.
-- name: SetTeamMemberRole :exec
UPDATE team_members
SET role = sqlc.arg(role), updated_at = now(),
    memory_learn_since = CASE WHEN role = sqlc.arg(role) THEN memory_learn_since ELSE now() END
WHERE team_id = sqlc.arg(team_id) AND user_id = sqlc.arg(user_id);

-- SetChannelUserName renames a channel user; a user who logs in keeps the
-- name their identity provider gives.
-- name: SetChannelUserName :execrows
UPDATE users SET name = $2, updated_at = now() WHERE id = $1 AND issuer = 'openarity:channel';

-- DropLostChannelMember takes a channel user no sender speaks as any more
-- out of their teams, as one kept because something names them: nobody speaks as
-- them, so they hold no role, count as no admin, and their schedules and
-- watchers stop at the next fire (the maker may not start runs). The teams
-- it left are returned, for what is remembered about them there.
-- name: DropLostChannelMember :many
DELETE FROM team_members tm USING users u
WHERE tm.user_id = u.id AND u.id = $1 AND u.issuer = 'openarity:channel'
  AND NOT EXISTS (SELECT 1 FROM channel_senders cs WHERE cs.user_id = u.id)
RETURNING tm.team_id;

-- UnbindTeamSenders takes a removed channel user's senders on the team's
-- channels: out of the team, they speak for nobody there. A user who logs
-- in keeps theirs, as before.
-- name: UnbindTeamSenders :exec
DELETE FROM channel_senders cs USING channels c, users u
WHERE cs.channel_id = c.id AND c.team_id = $1 AND cs.user_id = $2
  AND u.id = cs.user_id AND u.issuer = 'openarity:channel';
