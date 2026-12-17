// Package keys names the database keys a handler answers for: which refusal
// a write met, by the constraint that refused it.
package keys

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// holderKeys are the keys that hold an agent against its delete: a bot that
// speaks for it, and a custom channel whose default it is.
var holderKeys = map[string]bool{
	"bots_agent_fkey":             true,
	"channels_default_agent_fkey": true,
}

// namingKeys are the keys a write naming an agent meets: the holders', and
// a conversation's, which never refuses the agent's delete (it is SET NULL).
// Each also holds the agent to the row's own team.
var namingKeys = map[string]bool{
	"bots_agent_fkey":             true,
	"channels_default_agent_fkey": true,
	"sessions_agent_fkey":         true,
	"sessions_agent_in_team":      true,
}

// IsAgentHeld is whether err is an agent's delete refused because a bot or
// a channel still names it.
func IsAgentHeld(err error) bool {
	return constraintIn(err, holderKeys)
}

// IsAgentKey is whether err is a write naming an agent refused by its key:
// an agent deleted since it was checked, or one of another team. An agent's
// own delete refused by a holder is IsAgentHeld's.
func IsAgentKey(err error) bool {
	return constraintIn(err, namingKeys)
}

// IsChannelAgentTaken is whether err is the refusal of a second bot in one
// channel speaking for the same agent.
func IsChannelAgentTaken(err error) bool {
	return constraintIn(err, map[string]bool{"bots_channel_agent_key": true})
}

// Names is every constraint named here, for a test that holds each to the
// schema: a key renamed in a migration would otherwise stop matching unseen.
func Names() []string {
	names := []string{"bots_channel_agent_key"}
	for n := range namingKeys {
		names = append(names, n)
	}
	return names
}

func constraintIn(err error, keys map[string]bool) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && keys[pgErr.ConstraintName]
}
