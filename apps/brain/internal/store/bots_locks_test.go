package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// heldTx is a transaction held for the test, with lock_timeout short, and
// its backend's pid.
func heldTx(t *testing.T, s *Store) (pgx.Tx, *db.Queries, int) {
	t.Helper()
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) })
	if _, err := tx.Exec(t.Context(), `SET LOCAL lock_timeout = '300ms'`); err != nil {
		t.Fatal(err)
	}
	var pid int
	if err := tx.QueryRow(t.Context(), `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	return tx, db.New(tx), pid
}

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
		_, err := s.ChangeBot(context.WithoutCancel(t.Context()), ch.ID, db.UpdateBotParams{ID: ch.ID, TeamID: f.team, Name: &name}, BotGuard{
			After: func(db.Bot) error { close(in); <-release; return nil },
		})
		done <- err
	}()
	select {
	case <-in:
	case err := <-done:
		t.Fatalf("ChangeBot ended before its After: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("ChangeBot never reached its After")
	}
	_, delivery, _ := heldTx(t, s)
	_, shared := delivery.ShareChannel(t.Context(), ch.ID)
	_, deletion, _ := heldTx(t, s)
	deleting := deletion.LockChannel(t.Context(), ch.ID)
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("ChangeBot: %v", err)
	}
	if shared != nil {
		t.Errorf("a delivery's share waited on a bot's change: %v", shared)
	}
	if !lockTimedOut(deleting) {
		t.Errorf("a channel's delete beside a bot's change = %v, want it to wait (55P03)", deleting)
	}
}

// lockTimedOut is whether err is a lock not taken within lock_timeout.
func lockTimedOut(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "55P03"
}

// HoldChannelForBots holds the channel as a bot's change does: another
// change waits for it, a delivery does not.
func TestHoldingAChannelForBotsHoldsItAsAChangeDoes(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ch := connected(t, s, f.team, "telegram", "support tg", f.agent)
	var change, shared error
	err := s.HoldChannelForBots(t.Context(), ch.ID, func(context.Context) error {
		_, other, _ := heldTx(t, s)
		change = other.LockChannelForBots(t.Context(), ch.ID)
		_, delivery, _ := heldTx(t, s)
		_, shared = delivery.ShareChannel(t.Context(), ch.ID)
		return nil
	})
	if err != nil {
		t.Fatalf("HoldChannelForBots: %v", err)
	}
	if !lockTimedOut(change) || shared != nil {
		t.Errorf("another change = %v, a delivery = %v; want the change to wait and the delivery not", change, shared)
	}
}

// A deleted team's bot holds no platform user: its webhooks are refused,
// so the bot may be connected again in another team before the purge. A
// live team's still does.
func TestADeletedTeamsBotHoldsNoUser(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ref := "SupportBot"
	gone := connected(t, s, f.team, "telegram", "support tg", f.agent)
	if _, err := s.ChangeBot(t.Context(), gone.ID, db.UpdateBotParams{ID: gone.ID, TeamID: f.team, BotRef: &ref}, BotGuard{}); err != nil {
		t.Fatalf("naming the bot: %v", err)
	}
	other := connected(t, s, f.otherTeam, "telegram", "legal tg", f.outside)
	if kept, err := s.NameBot(t.Context(), other.ID, "telegram", ref); err != nil || kept {
		t.Fatalf("NameBot while its team is live = %v, %v; want not kept", kept, err)
	}

	exec(t, s, `UPDATE teams SET deleted_at = now() WHERE id = $1`, f.team)
	if kept, err := s.NameBot(t.Context(), other.ID, "telegram", ref); err != nil || !kept {
		t.Errorf("NameBot with a deleted team's user = %v, %v; want kept", kept, err)
	}
	arg := botArg(other, insertAgent(t, s, f.otherTeam, "clerk"), "clerk")
	arg.BotRef = &ref
	if _, err := s.AddBot(t.Context(), arg, BotGuard{}); !errors.Is(err, ErrBotTaken) {
		t.Errorf("a second bot of the same user, the first live = %v, want ErrBotTaken", err)
	}
}

// A team whose bot's user another team connected while it was deleted is
// not restored: two live bots would share one webhook. Once that bot goes,
// it is.
func TestATeamWhoseBotIsConnectedElsewhereIsNotRestored(t *testing.T) {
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
		t.Fatalf("NameBot = %v, %v", kept, err)
	}

	if _, err := s.RestoreTeam(t.Context(), f.team); !errors.Is(err, ErrBotTaken) {
		t.Fatalf("RestoreTeam = %v, want ErrBotTaken", err)
	}
	if deleted := scalar[bool](t, s, `SELECT deleted_at IS NOT NULL FROM teams WHERE id = $1`, f.team); !deleted {
		t.Fatal("a refused restore restored the team")
	}
	if err := s.DeleteChannel(t.Context(), other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestoreTeam(t.Context(), f.team); err != nil {
		t.Errorf("RestoreTeam once the other bot went = %v", err)
	}
}

// A channel's delete takes its number before the channel, as a bot's change
// does: held on the number, the delete holds nothing of the channel, so the
// change it waits behind can take the channel and finish.
func TestAChannelsDeleteTakesItsNumberFirst(t *testing.T) {
	s := queryStore(t)
	f := newBotFixture(t, s)
	ch := connected(t, s, f.team, "whatsapp", "line", f.agent)
	if err := s.EnsureWhatsAppAccounts(t.Context()); err != nil {
		t.Fatalf("EnsureWhatsAppAccounts: %v", err)
	}
	onNumber(t, s, ch, "9194"+uuid.NewString()[:8], 1, nil)

	tx, change, pid := heldTx(t, s)
	if err := change.LockWhatsAppNumber(t.Context(), ch.ID); err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() { deleted <- s.DeleteChannel(context.WithoutCancel(t.Context()), ch.ID) }()
	waitBlockedOn(t, s, pid, "the delete waiting on the number")
	if err := change.LockChannelForBots(t.Context(), ch.ID); err != nil {
		t.Errorf("the change could not take the channel the delete waits behind: %v", err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; err != nil {
		t.Errorf("DeleteChannel: %v", err)
	}
}

// Run together, a channel's delete and a change of its bot on a linked
// number never deadlock.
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
