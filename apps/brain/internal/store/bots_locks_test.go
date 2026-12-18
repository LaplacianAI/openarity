package store

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A bot's change holds its channel against another change and its delete,
// but never against a delivery's or a bind's share of it: a slow After
// (the secret store) does not hold up the channel's messages.
func TestABotChangeDoesNotHoldUpItsChannelsMessages(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ch := connected(t, s, f.team, "telegram", "support tg", f.agent)
	in, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	name := "triage"
	go func() {
		_, err := s.ChangeBot(t.Context(), ch.ID, db.UpdateBotParams{ID: ch.ID, TeamID: f.team, Name: &name}, BotGuard{
			After: func(db.Bot) error { close(in); <-release; return nil },
		})
		done <- err
	}()
	<-in
	tries := func(lock string) error {
		tx, err := s.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(t.Context()) }()
		if _, err := tx.Exec(t.Context(), `SET LOCAL lock_timeout = '300ms'`); err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(t.Context(), `SELECT id FROM channels WHERE id = $1 `+lock, ch.ID)
		return err
	}
	shared, deleting := tries("FOR KEY SHARE"), tries("FOR UPDATE")
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("ChangeBot: %v", err)
	}
	if shared != nil {
		t.Errorf("a delivery's share waited on a bot's change: %v", shared)
	}
	if deleting == nil {
		t.Error("a channel's delete went ahead of a bot's change")
	}
}

// A deleted team's bot holds no platform user: its webhooks are refused,
// so the bot may be connected again elsewhere before the purge.
func TestADeletedTeamsBotHoldsNoUser(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ref := "SupportBot"
	gone := connected(t, s, f.team, "telegram", "support tg", f.agent)
	if _, err := s.ChangeBot(t.Context(), gone.ID, db.UpdateBotParams{ID: gone.ID, TeamID: f.team, BotRef: &ref}, BotGuard{}); err != nil {
		t.Fatalf("naming the bot: %v", err)
	}
	exec(t, s, `UPDATE teams SET deleted_at = now() WHERE id = $1`, f.team)

	other := connected(t, s, f.otherTeam, "telegram", "legal tg", f.outside)
	if kept, err := s.NameBot(t.Context(), other.ID, "telegram", ref); err != nil || !kept {
		t.Errorf("NameBot with a deleted team's user = %v, %v; want kept", kept, err)
	}
	if _, err := s.ChangeBot(t.Context(), other.ID, db.UpdateBotParams{ID: other.ID, TeamID: f.otherTeam, BotRef: &ref}, BotGuard{}); err != nil {
		t.Errorf("ChangeBot to a deleted team's user = %v, want it taken", err)
	}
}

// A channel's delete and a change of its bot on a linked number take the
// number then the channel, both: neither waits on the other in turn.
func TestDeletingAChannelAndChangingItsBotDoNotDeadlock(t *testing.T) {
	s := queryStore(t)
	f := newBotFixture(t, s)
	for round := range 30 {
		ch := connected(t, s, f.team, "whatsapp", fmt.Sprintf("line %d", round), insertAgent(t, s, f.team, fmt.Sprintf("a%d", round)))
		if err := s.EnsureWhatsAppAccounts(t.Context()); err != nil {
			t.Fatalf("EnsureWhatsAppAccounts: %v", err)
		}
		onNumber(t, s, ch, "9194"+uuid.NewString()[:8], 1, nil)
		name := "renamed"
		change := func() error {
			_, err := s.ChangeBot(t.Context(), ch.ID, db.UpdateBotParams{ID: ch.ID, TeamID: f.team, Name: &name}, BotGuard{})
			return err
		}
		del := func() error { return s.DeleteChannel(t.Context(), ch.ID) }
		for _, err := range together(change, del) {
			if deadlocked(err) {
				t.Fatalf("round %d: deadlocked: %v", round, err)
			}
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				t.Fatalf("round %d: %v", round, err)
			}
		}
	}
}
