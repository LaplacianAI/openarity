package store

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// agentKeys are the keys that hold an agent to what names it: a bot that
// speaks for it, a custom channel whose default it is, and a conversation
// started with it. Each also holds the agent to the row's own team. A
// conversation's key never refuses the agent's delete (it is SET NULL), so
// only a write naming an agent meets it.
var agentKeys = map[string]bool{
	"bots_agent_fkey":             true,
	"channels_default_agent_fkey": true,
	"sessions_agent_fkey":         true,
	"sessions_agent_in_team":      true,
}

// IsAgentKey is whether err is a refusal by a key that holds an agent to a
// bot, a channel or a conversation: an agent named by one deleted, or one of
// another team named.
func IsAgentKey(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && agentKeys[pgErr.ConstraintName]
}

// IsChannelAgentTaken is whether err is the refusal of a second bot in one
// channel speaking for the same agent.
func IsChannelAgentTaken(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.ConstraintName == "bots_channel_agent_key"
}
