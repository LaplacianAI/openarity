// Package dbkeys names the database keys a handler answers for: which
// refusal a write met, by the constraint or unique index that refused it.
package dbkeys

import (
	"errors"
	"slices"

	"github.com/jackc/pgx/v5/pgconn"
)

// kind is what a key holds.
type kind int

const (
	// holder holds an agent against its delete, and refuses a write that
	// names an agent deleted or of another team.
	holder kind = iota
	// naming refuses a write that names an agent deleted or of another
	// team, and never an agent's delete (it is SET NULL).
	naming
	// channelAgent refuses a second bot in one channel for one agent.
	channelAgent
)

var keys = map[string]kind{
	"bots_agent_fkey":             holder,
	"channels_default_agent_fkey": holder,
	"sessions_agent_fkey":         naming,
	"sessions_agent_in_team":      naming,
	"bots_channel_agent_key":      channelAgent,
}

// IsAgentHeld is whether err is an agent's delete refused because a bot or
// a channel still names it.
func IsAgentHeld(err error) bool {
	k, ok := of(err)
	return ok && k == holder
}

// IsAgentRefused is whether err is a write naming an agent refused by its key:
// an agent deleted since it was checked, or one of another team. An agent's
// own delete refused by a holder is IsAgentHeld's.
func IsAgentRefused(err error) bool {
	k, ok := of(err)
	return ok && (k == holder || k == naming)
}

// IsChannelAgentTaken is whether err is the refusal of a second bot in one
// channel speaking for the same agent.
func IsChannelAgentTaken(err error) bool {
	k, ok := of(err)
	return ok && k == channelAgent
}

// Names is every key named here, sorted, for a test that holds each to the
// schema: a key renamed in a migration would otherwise stop matching unseen.
func Names() []string {
	names := make([]string, 0, len(keys))
	for n := range keys {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

func of(err error) (kind, bool) {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return 0, false
	}
	k, ok := keys[pgErr.ConstraintName]
	return k, ok
}
