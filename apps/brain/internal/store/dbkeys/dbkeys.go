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
	// naming is as holder for a write, and never refuses an agent's delete
	// (it is SET NULL).
	naming
	// channelAgent refuses a second bot in one channel for one agent.
	channelAgent
	// channelWord refuses a second bot in one channel called by one word.
	channelWord
)

// The SQLSTATEs the keys refuse with: a foreign key's, and a unique index's.
const (
	foreignKeyViolation = "23503"
	uniqueViolation     = "23505"
)

// key is what a constraint holds and the SQLSTATE it refuses with, so an
// error from the same name with another code (a rename, a check) is none.
type key struct {
	kind kind
	code string
}

var keys = map[string]key{
	"bots_agent_fkey":             {holder, foreignKeyViolation},
	"channels_default_agent_fkey": {holder, foreignKeyViolation},
	"sessions_agent_fkey":         {naming, foreignKeyViolation},
	"sessions_agent_in_team":      {naming, foreignKeyViolation},
	"bots_channel_agent_key":      {channelAgent, uniqueViolation},
	"bots_channel_word_key":       {channelWord, uniqueViolation},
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

// IsChannelWordTaken is whether err is the refusal of a second bot in one
// channel called by the same word.
func IsChannelWordTaken(err error) bool {
	k, ok := of(err)
	return ok && k == channelWord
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

// IsUnique is whether the key named is a unique one (refusing with 23505),
// not a foreign key, for the test that holds each to the schema's kind.
func IsUnique(name string) bool { return keys[name].code == uniqueViolation }

func of(err error) (kind, bool) {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return 0, false
	}
	k, ok := keys[pgErr.ConstraintName]
	if !ok || k.code != pgErr.Code {
		return 0, false
	}
	return k.kind, true
}
