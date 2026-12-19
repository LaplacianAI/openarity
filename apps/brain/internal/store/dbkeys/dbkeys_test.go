package dbkeys

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// Each key answers as its kind, through a wrapped error too; any other
// constraint, or an error that is no database's, answers as none.
func TestEachKeyAnswersAsItsKind(t *testing.T) {
	t.Parallel()

	refused := func(code, name string) error {
		return fmt.Errorf("write: %w", &pgconn.PgError{Code: code, ConstraintName: name})
	}
	for _, c := range []struct {
		name                              string
		err                               error
		held, refused, taken, word, named bool
	}{
		{"a bot's agent", refused("23503", "bots_agent_fkey"), true, true, false, false, false},
		{"a custom channel's default", refused("23503", "channels_default_agent_fkey"), true, true, false, false, false},
		{"a conversation's agent", refused("23503", "sessions_agent_fkey"), false, true, false, false, false},
		{"a conversation's agent of another team", refused("23503", "sessions_agent_in_team"), false, true, false, false, false},
		{"a second bot for one agent", refused("23505", "bots_channel_agent_key"), false, false, true, false, false},
		{"a second bot for one word", refused("23505", "bots_channel_word_key"), false, false, false, true, false},
		{"a second channel for one name", refused("23505", "channels_team_name_key"), false, false, false, false, true},
		{"a key's name with another code", refused("23514", "bots_agent_fkey"), false, false, false, false, false},
		{"a unique key's name with a foreign key's code", refused("23503", "bots_channel_agent_key"), false, false, false, false, false},
		{"another key", refused("23503", "runs_agent_fkey"), false, false, false, false, false},
		{"no database's", errors.New("connection reset"), false, false, false, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := [5]bool{
				IsAgentHeld(c.err), IsAgentRefused(c.err), IsChannelAgentTaken(c.err), IsChannelWordTaken(c.err),
				IsChannelNameTaken(c.err),
			}
			if want := [5]bool{c.held, c.refused, c.taken, c.word, c.named}; got != want {
				t.Errorf("held, refused, taken, word, named = %v; want %v", got, want)
			}
		})
	}
}
