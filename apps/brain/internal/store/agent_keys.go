package store

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// agentKeys are the keys that hold an agent to what names it: a bot that
// speaks for it, and a custom channel whose default it is. Each also holds
// the agent to the row's own team.
var agentKeys = map[string]bool{"bots_agent_fkey": true, "channels_default_agent_fkey": true}

// IsAgentKey is whether err is a refusal by a key that holds an agent to a
// bot or a channel: an agent named by one deleted, or one of another team
// named.
func IsAgentKey(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && agentKeys[pgErr.ConstraintName]
}
