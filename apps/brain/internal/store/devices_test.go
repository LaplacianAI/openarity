package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// app is a team with its app channel, and one person of it.
type app struct {
	s       *Store
	team    uuid.UUID
	channel db.Channel
	person  uuid.UUID
}

func newApp(t *testing.T, s *Store, name string) app {
	t.Helper()
	team := mustCreate(t, s, name).ID
	a := app{s: s, team: team, channel: mustCreateChannel(t, s, team, db.DeviceProvider, "Openarity app")}
	a.person = a.member(t, "member")
	return a
}

func (a app) member(t *testing.T, role string) uuid.UUID {
	t.Helper()
	u := mustUser(t, a.s)
	addMember(t, a.s, a.team, u, role)
	return u
}

// press is a person pressing Link: a device waiting, and what claims it.
func (a app) press(t *testing.T, who uuid.UUID, name string) (db.Device, db.ClaimDeviceParams) {
	t.Helper()
	_, pass := auth.NewDeviceSecret(auth.DevicePass)
	_, key := auth.NewDeviceSecret(auth.DeviceKey)
	challenge, _ := auth.ChallengeOf(uuid.NewString() + uuid.NewString())
	d, err := a.s.CreateDevice(t.Context(), db.CreateDeviceParams{
		TeamID: a.team, ChannelID: a.channel.ID, UserID: who, Name: name, Platform: "macos",
		PassHash: pass, Challenge: challenge, PassSeconds: 60,
	})
	if err != nil {
		t.Fatalf("CreateDevice: %v", err)
	}
	return d, db.ClaimDeviceParams{PassHash: pass, Challenge: challenge, KeyHash: key, AppVersion: "0.1.0"}
}

// link is a device linked, and the hash of its key.
func (a app) link(t *testing.T, who uuid.UUID, name string) (uuid.UUID, []byte) {
	t.Helper()
	d, claim := a.press(t, who, name)
	if _, err := a.s.ClaimDevice(t.Context(), claim); err != nil {
		t.Fatalf("ClaimDevice: %v", err)
	}
	return d.ID, claim.KeyHash
}

func (a app) chat(t *testing.T, who uuid.UUID) db.Session {
	t.Helper()
	ss, err := a.s.EnsureSession(t.Context(), db.EnsureSessionParams{
		TeamID: a.team, ChannelID: a.channel.ID, ProviderRef: who.String(), Kind: "direct", UserID: &who,
	})
	if err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	return ss
}

// asks is who saying something on device, and the run it starts.
func (a app) asks(t *testing.T, who uuid.UUID, device *uuid.UUID, text string) (uuid.UUID, db.Run) {
	t.Helper()
	return a.calls(t, a.channel.ID, who, device, text)
}

// calls is the same, of one of the channel's bots.
func (a app) calls(t *testing.T, bot, who uuid.UUID, device *uuid.UUID, text string) (uuid.UUID, db.Run) {
	t.Helper()
	ss := a.chat(t, who)
	m := a.says(t, who, device, text)
	r, err := a.s.CreateChannelRun(t.Context(), db.CreateChannelRunParams{
		ID: uuid.New(), TeamID: a.team, SessionID: ss.ID, UserID: &who, Input: text, MessageID: &m, BotID: &bot,
	})
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	a.takes(t, m, r.ID)
	return m, r
}

// says is who saying something on device that nobody has heard yet.
func (a app) says(t *testing.T, who uuid.UUID, device *uuid.UUID, text string) uuid.UUID {
	t.Helper()
	m, err := a.s.InsertMessage(t.Context(), db.InsertMessageParams{
		ChannelID: a.channel.ID, SessionID: a.chat(t, who).ID, UserID: who, ExternalID: uuid.NewString(), Text: text, DeviceID: device,
	})
	if err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	return m
}

// coder is a second agent on the channel, called by its name.
func (a app) coder(t *testing.T) db.Bot {
	t.Helper()
	agent, word := mustCreateAgent(t, a.s, a.team, "coder").ID, "Coder"
	bot, err := a.s.AddBot(t.Context(), db.CreateAddedBotParams{
		TeamID: a.team, ChannelID: a.channel.ID, AgentID: &agent, Name: "coder", TriggerWord: &word,
	}, BotGuard{})
	if err != nil {
		t.Fatalf("AddBot: %v", err)
	}
	return bot
}

// takes is a run asked something, and having read it, as the gateway and the
// run leave it.
func (a app) takes(t *testing.T, message, run uuid.UUID) {
	t.Helper()
	if err := a.s.MarkMessageAsks(t.Context(), db.MarkMessageAsksParams{MessageID: message, RunID: run}); err != nil {
		t.Fatalf("MarkMessageAsks: %v", err)
	}
	if _, err := a.s.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: run, Only: &message}); err != nil {
		t.Fatalf("ConsumeMessages: %v", err)
	}
}

func (a app) signOut(ctx context.Context, device, by uuid.UUID, anyOwner bool) (db.Device, error) {
	return a.s.SignOutDevice(ctx, db.MarkDeviceSignedOutParams{
		ID: device, ChannelID: a.channel.ID, TeamID: a.team, By: by, AnyOwner: anyOwner,
	})
}

func (a app) opens(t *testing.T, key []byte) bool {
	t.Helper()
	_, err := a.s.DeviceByKey(t.Context(), key)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("DeviceByKey: %v", err)
	}
	return err == nil
}

// The pass goes through a browser, whose history keeps it: it must be worth
// nothing without the secret the app kept, and nothing the second time.
func TestAPassLinksADeviceOnceAndOnlyWithTheSecretBehindItsChallenge(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "claims")
	d, claim := a.press(t, a.person, "Sam's Mac")
	if a.opens(t, claim.KeyHash) {
		t.Fatal("a device nobody claimed has a key that works")
	}

	stolen := claim
	stolen.Challenge, _ = auth.ChallengeOf(uuid.NewString() + uuid.NewString())
	if _, err := a.s.ClaimDevice(t.Context(), stolen); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("the pass with another secret: %v, want no row", err)
	}

	got, err := a.s.ClaimDevice(t.Context(), claim)
	if err != nil || got.ID != d.ID || got.TeamName != "claims" {
		t.Fatalf("ClaimDevice = %+v, %v; want device %s of its team", got, err, d.ID)
	}
	row, err := a.s.DeviceByKey(t.Context(), claim.KeyHash)
	if err != nil {
		t.Fatalf("DeviceByKey: %v", err)
	}
	if row.Device.ID != d.ID || row.Device.UserID != a.person || row.Device.AppVersion != "0.1.0" || row.Stale {
		t.Errorf("the key speaks for %+v (stale %v), want the device just linked, just seen", row.Device, row.Stale)
	}

	again := claim
	_, again.KeyHash = auth.NewDeviceSecret(auth.DeviceKey)
	if _, err := a.s.ClaimDevice(t.Context(), again); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("the pass a second time: %v, want no row", err)
	}
	if !a.opens(t, claim.KeyHash) {
		t.Error("a second claim took the first one's key away")
	}
}

func TestAPassIsDeadOnceItsMinuteIsOver(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "late")
	d, claim := a.press(t, a.person, "Mac")
	if in := time.Until(*d.PassExpiresAt); in < 50*time.Second || in > 70*time.Second {
		t.Errorf("the pass lives %s, want the minute asked for", in)
	}
	exec(t, a.s, `UPDATE devices SET pass_expires_at = now() - interval '1 second' WHERE id = $1`, d.ID)
	if _, err := a.s.ClaimDevice(t.Context(), claim); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a pass past its minute: %v, want no row", err)
	}
}

// A person who pressed Link twice has one pass that works, the last: the one
// left in the browser's history is dead, and nothing of it is kept.
func TestPressingLinkAgainMakesTheEarlierPassDead(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "twice")
	other := a.member(t, "member")
	_, theirs := a.press(t, other, "Priya's Mac")
	_, first := a.press(t, a.person, "Mac")
	_, second := a.press(t, a.person, "Mac")

	if _, err := a.s.ClaimDevice(t.Context(), first); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("the first pass: %v, want no row", err)
	}
	for who, claim := range map[string]db.ClaimDeviceParams{"the second": second, "another person's": theirs} {
		if _, err := a.s.ClaimDevice(t.Context(), claim); err != nil {
			t.Errorf("%s pass: %v, want it to link", who, err)
		}
	}
	if n := scalar[int](t, a.s, `SELECT count(*) FROM devices`); n != 2 {
		t.Errorf("%d devices, want the two linked and nothing left of the first press", n)
	}
	// A linked device is no earlier press: linking another leaves it be.
	a.press(t, a.person, "Second Mac")
	if !a.opens(t, second.KeyHash) {
		t.Error("pressing Link for another computer signed the first out")
	}
}

func TestADeviceLinksOnlyToAnAppChannelOfTheTeamNamed(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "where")
	slack := mustCreateChannel(t, a.s, a.team, "slack", "support")
	elsewhere := newApp(t, a.s, "elsewhere")
	for name, arg := range map[string]db.CreateDeviceParams{
		"a Slack channel":         {TeamID: a.team, ChannelID: slack.ID},
		"another team's channel":  {TeamID: a.team, ChannelID: elsewhere.channel.ID},
		"a channel that is gone":  {TeamID: a.team, ChannelID: uuid.New()},
		"the channel, not a team": {TeamID: uuid.New(), ChannelID: a.channel.ID},
	} {
		arg.UserID, arg.Name, arg.Platform, arg.PassSeconds = a.person, "Mac", "macos", 60
		_, arg.PassHash = auth.NewDeviceSecret(auth.DevicePass)
		arg.Challenge = make([]byte, 32)
		if _, err := a.s.CreateDevice(t.Context(), arg); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("a device on %s: %v, want no row", name, err)
		}
	}
}

// A key is asked about on every call, and says no the moment its person is
// out of the team or the team is deleted, whatever else was or was not done.
func TestAKeySpeaksOnlyForAMemberOfALiveTeam(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "speaks")
	_, key := a.link(t, a.person, "Mac")
	_, waiting := a.press(t, a.person, "Next Mac")
	if !a.opens(t, key) {
		t.Fatal("a member's key does not work")
	}

	exec(t, a.s, `UPDATE teams SET deleted_at = now() WHERE id = $1`, a.team)
	if a.opens(t, key) {
		t.Error("the key works in a deleted team")
	}
	if _, err := a.s.ClaimDevice(t.Context(), waiting); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a pass claimed in a deleted team: %v, want no row", err)
	}
	exec(t, a.s, `UPDATE teams SET deleted_at = NULL WHERE id = $1`, a.team)
	if !a.opens(t, key) {
		t.Error("the key does not work in the team restored")
	}

	exec(t, a.s, `DELETE FROM team_members WHERE user_id = $1`, a.person)
	if a.opens(t, key) {
		t.Error("the key works for someone out of the team")
	}
	if _, err := a.s.ClaimDevice(t.Context(), waiting); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a pass claimed by someone out of the team: %v, want no row", err)
	}
}

func TestADeviceIsMarkedAsSeenOnceAMinute(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "seen")
	id, key := a.link(t, a.person, "Mac")
	exec(t, a.s, `UPDATE devices SET last_seen_at = now() - interval '61 seconds' WHERE id = $1`, id)
	if row, err := a.s.DeviceByKey(t.Context(), key); err != nil || !row.Stale {
		t.Fatalf("a device last seen a minute ago: stale %v, %v; want stale", row.Stale, err)
	}
	if err := a.s.SeeDevice(t.Context(), id); err != nil {
		t.Fatalf("SeeDevice: %v", err)
	}
	if row, err := a.s.DeviceByKey(t.Context(), key); err != nil || row.Stale {
		t.Errorf("a device just seen: stale %v, %v; want not", row.Stale, err)
	}
}

// Signed out, a key opens nothing from the next call on, and its device can
// be told who did it. A row that lost its hash could only say "not linked".
func TestASignedOutKeyOpensNothingAndSaysWhoSignedItOut(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "signs-out")
	admin := a.member(t, "admin")
	exec(t, a.s, `UPDATE users SET email = 'priya@acme.test' WHERE id = $1`, admin)
	id, key := a.link(t, a.person, "Mac")
	if _, err := a.s.SignedOutDevice(t.Context(), key); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("a linked device reads as signed out: %v", err)
	}

	if _, err := a.signOut(t.Context(), id, admin, false); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("someone else's device, without the right to: %v, want no row", err)
	}
	if !a.opens(t, key) {
		t.Fatal("a refused sign-out took the key away")
	}
	if _, err := a.signOut(t.Context(), id, admin, true); err != nil {
		t.Fatalf("SignOutDevice: %v", err)
	}

	if a.opens(t, key) {
		t.Error("the key still works")
	}
	row, err := a.s.SignedOutDevice(t.Context(), key)
	if err != nil || row.SignedOutBy != "priya@acme.test" || time.Since(row.SignedOutAt) > time.Minute {
		t.Errorf("SignedOutDevice = %+v, %v; want priya@acme.test, just now", row, err)
	}
	if _, err := a.signOut(t.Context(), id, a.person, false); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("signed out a second time: %v, want no row", err)
	}
	if by := scalar[uuid.UUID](t, a.s, `SELECT signed_out_by FROM devices WHERE id = $1`, id); by != admin {
		t.Errorf("signed out by %s, want the admin who did", by)
	}
}

// A lost computer's orders do not go on: what was begun on it stops, at
// once where no worker holds it, and at the worker's next look where one
// does. What the same person began elsewhere is not its to stop.
func TestSigningADeviceOutStopsWhatWasBegunOnItAlone(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "stops")
	lost, _ := a.link(t, a.person, "Lost Mac")
	kept, _ := a.link(t, a.person, "Kept Mac")

	_, done := a.asks(t, a.person, &lost, "over already")
	settle(t, a.s, done.ID)
	_, running := a.asks(t, a.person, &lost, "at work")
	exec(t, a.s, `UPDATE runs SET status = 'running', worker = 'w1', heartbeat_at = now() WHERE id = $1`, running.ID)
	other := a.member(t, "member")
	theirs, _ := a.link(t, other, "Priya's Mac")
	_, others := a.asks(t, other, &theirs, "not yours")
	_, elsewhere := a.calls(t, a.coder(t).ID, a.person, &kept, "from the other one")

	if _, err := a.signOut(t.Context(), lost, a.person, false); err != nil {
		t.Fatalf("SignOutDevice: %v", err)
	}
	asked := `SELECT cancel_requested_at IS NOT NULL OR status = 'cancelled' FROM runs WHERE id = $1`
	if !scalar[bool](t, a.s, asked, running.ID) {
		t.Error("the run at work on the lost device was not asked to stop")
	}
	if scalar[bool](t, a.s, asked, others.ID) {
		t.Error("another person's run was stopped")
	}
	if scalar[bool](t, a.s, asked, elsewhere.ID) {
		t.Error("a run they began on their other device was stopped")
	}
	if st := scalar[string](t, a.s, `SELECT status FROM runs WHERE id = $1`, done.ID); st != "succeeded" {
		t.Errorf("a run that was over is %s now", st)
	}

	settle(t, a.s, running.ID)
	_, queued := a.asks(t, a.person, &kept, "from the other one")
	if _, err := a.signOut(t.Context(), kept, a.person, false); err != nil {
		t.Fatalf("SignOutDevice: %v", err)
	}
	if st := scalar[string](t, a.s, `SELECT status FROM runs WHERE id = $1`, queued.ID); st != "cancelled" {
		t.Errorf("a queued run of the device is %s, want cancelled at once", st)
	}
}

// What was said on a lost computer may be work for a run begun at a desk: one
// that read it, and one that has yet to. Both would carry it out.
func TestSigningADeviceOutStopsARunItOnlySpokeTo(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "steers")
	lost, _ := a.link(t, a.person, "Lost Mac")
	asked := `SELECT cancel_requested_at IS NOT NULL OR status = 'cancelled' FROM runs WHERE id = $1`
	for what, read := range map[string]bool{"it read what was said": true, "it has yet to": false} {
		_, run := a.asks(t, a.person, nil, "begun at the desk")
		m := a.says(t, a.person, &lost, "and ship it")
		askOf(t, a.s, m, run.ID)
		if read {
			consume(t, a.s, run.ID, &m)
		}
		exec(t, a.s, `UPDATE devices SET key_hash = NULL, spent_key_hash = decode(md5(random()::text), 'hex'), signed_out_at = now() WHERE id = $1`, lost)
		if err := a.s.StopSignedOutDevice(t.Context(), lost); err != nil {
			t.Fatalf("StopSignedOutDevice: %v", err)
		}
		if !scalar[bool](t, a.s, asked, run.ID) {
			t.Errorf("%s, and goes on", what)
		}
		settle(t, a.s, run.ID)
	}
}

// Words that came too late for the run they were sent to are what the next one
// begins with.
func TestSigningADeviceOutStopsTheRunThatCameOfItsLateWords(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "late-words")
	lost, _ := a.link(t, a.person, "Lost Mac")
	_, run := a.asks(t, a.person, nil, "begun at the desk")
	exec(t, a.s, `UPDATE runs SET status = 'running', worker = 'w1', heartbeat_at = now() WHERE id = $1`, run.ID)
	askOf(t, a.s, a.says(t, a.person, &lost, "and ship it"), run.ID)
	addSteer(t, a.s, run.ID, "and ship it")
	next := endRun(t, a.s, run.ID, "succeeded")
	if next == uuid.Nil {
		t.Fatal("nothing carries on with the late words")
	}

	if _, err := a.signOut(t.Context(), lost, a.person, false); err != nil {
		t.Fatalf("SignOutDevice: %v", err)
	}
	if st := scalar[string](t, a.s, `SELECT status FROM runs WHERE id = $1`, next); st != "cancelled" {
		t.Errorf("the run that carries on is %s, want cancelled", st)
	}
}

// A run that ends as it is asked to stop may start another, for what came too
// late for it. That one took words of the device too, and nobody had listed it.
func TestAStopLooksAgainForWhatARunStartedAsItEnded(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "again")
	lost, _ := a.link(t, a.person, "Lost Mac")
	late, over := a.asks(t, a.person, &lost, "and tell them")
	settle(t, a.s, over.ID)
	_, first := a.asks(t, a.person, &lost, "ship it")
	_, next := a.calls(t, a.coder(t).ID, a.person, nil, "from the desk")
	exec(t, a.s, `CREATE FUNCTION hand_on() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN UPDATE message_asks SET consumed_by = '`+next.ID.String()+`' WHERE message_id = '`+late.String()+`'; RETURN NEW; END $$`)
	exec(t, a.s, `CREATE TRIGGER hand_on AFTER UPDATE ON runs FOR EACH ROW WHEN (NEW.id = '`+first.ID.String()+`' AND NEW.status = 'cancelled') EXECUTE FUNCTION hand_on()`)

	if _, err := a.signOut(t.Context(), lost, a.person, false); err != nil {
		t.Fatalf("SignOutDevice: %v", err)
	}
	if st := scalar[string](t, a.s, `SELECT status FROM runs WHERE id = $1`, next.ID); st != "cancelled" {
		t.Errorf("the run that got the late words is %s, want cancelled", st)
	}
}

// Words from a device may be stored just after it was signed out, by a request
// that read its key just before. What they began is stopped by whoever stored
// them, and on a device still linked, nothing is.
func TestWhatASignedOutDeviceBeginsLateIsStopped(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "late")
	id, _ := a.link(t, a.person, "Mac")
	status := func(run db.Run) string {
		t.Helper()
		if err := a.s.StopSignedOutDevice(t.Context(), id); err != nil {
			t.Fatalf("StopSignedOutDevice: %v", err)
		}
		return scalar[string](t, a.s, `SELECT status FROM runs WHERE id = $1`, run.ID)
	}

	_, run := a.asks(t, a.person, &id, "in time")
	if st := status(run); st != "queued" {
		t.Errorf("a linked device's run is %s, want it left alone", st)
	}
	if _, err := a.signOut(t.Context(), id, a.person, false); err != nil {
		t.Fatalf("SignOutDevice: %v", err)
	}
	_, late := a.asks(t, a.person, &id, "too late")
	if st := status(late); st != "cancelled" {
		t.Errorf("a run begun after the sign-out is %s, want cancelled", st)
	}
}

// A device that signs itself out goes as it asks: its connection ending must
// not leave what it began at work.
func TestWhatADeviceBeganIsStoppedThoughItHungUp(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "hangs-up")
	id, _ := a.link(t, a.person, "Mac")
	_, run := a.asks(t, a.person, &id, "work")

	// Held by another, the run cannot be asked until the caller has gone.
	tx, err := a.s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM runs WHERE id = $1 FOR UPDATE`, run.ID); err != nil {
		t.Fatal(err)
	}
	ctx, hangUp := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := a.signOut(ctx, id, a.person, false)
		done <- err
	}()
	waitBlockedBy(t, a.s, tx)
	hangUp()
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("SignOutDevice: %v", err)
	}
	if st := scalar[string](t, a.s, `SELECT status FROM runs WHERE id = $1`, run.ID); st != "cancelled" {
		t.Errorf("the run is %s, want cancelled", st)
	}
}

// Someone taken out of a team and let back in later links again: a key from
// before must not work again, and membership alone cannot tell the two.
func TestLeavingATeamSignsAPersonsDevicesOutForGood(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "leaves")
	other := a.member(t, "member")
	priyas, theirs := a.link(t, other, "Priya's Mac")
	elsewhere := newApp(t, a.s, "leaves-not")
	addMember(t, a.s, elsewhere.team, a.person, "member")
	_, there := elsewhere.link(t, a.person, "Mac")
	mac, key := a.link(t, a.person, "Mac")
	_, waiting := a.press(t, a.person, "Next Mac")
	_, run := a.asks(t, a.person, &mac, "work")
	_, others := a.asks(t, other, &priyas, "work of mine")

	if err := a.s.RemoveMember(t.Context(), a.team, a.person); err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	addMember(t, a.s, a.team, a.person, "member")

	if a.opens(t, key) {
		t.Error("a key from before works again for someone let back in")
	}
	if _, err := a.s.ClaimDevice(t.Context(), waiting); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a pass from before: %v, want no row", err)
	}
	row, err := a.s.SignedOutDevice(t.Context(), key)
	if err != nil || row.SignedOutBy != "" {
		t.Errorf("SignedOutDevice = %+v, %v; want signed out by nobody", row, err)
	}
	if !a.opens(t, theirs) || !elsewhere.opens(t, there) {
		t.Error("another person's device, or theirs in another team, was signed out too")
	}
	for what, want := range map[uuid.UUID]string{run.ID: "cancelled", others.ID: "queued"} {
		if st := scalar[string](t, a.s, `SELECT status FROM runs WHERE id = $1`, what); st != want {
			t.Errorf("a run is %s, want %s: what they began stops, and nobody else's does", st, want)
		}
	}
}

// A claim and a removal in the same moment: whichever goes first, no device
// is left linked for someone who is out. The interleaving is imposed: one
// holds, the other is seen waiting on it.
func TestAClaimAndARemovalAtOnceLeaveNoDeviceLinked(t *testing.T) {
	t.Parallel()

	t.Run("the claim first", func(t *testing.T) {
		t.Parallel()
		a := newApp(t, queryStore(t), "claim-first")
		_, claim := a.press(t, a.person, "Mac")
		tx, err := a.s.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
		if _, err := db.New(tx).ClaimDevice(t.Context(), claim); err != nil {
			t.Fatalf("ClaimDevice: %v", err)
		}
		done := make(chan error, 1)
		go func() { done <- a.s.RemoveMember(t.Context(), a.team, a.person) }()
		waitBlockedBy(t, a.s, tx)
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatalf("RemoveMember: %v", err)
		}
		addMember(t, a.s, a.team, a.person, "member")
		if a.opens(t, claim.KeyHash) {
			t.Error("a device claimed as its person was removed stayed linked")
		}
	})

	t.Run("the removal first", func(t *testing.T) {
		t.Parallel()
		a := newApp(t, queryStore(t), "removal-first")
		_, claim := a.press(t, a.person, "Mac")
		tx, err := a.s.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
		if err := db.New(tx).RemoveTeamMember(t.Context(), db.RemoveTeamMemberParams{TeamID: a.team, UserID: a.person}); err != nil {
			t.Fatalf("RemoveTeamMember: %v", err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := a.s.ClaimDevice(t.Context(), claim)
			done <- err
		}()
		waitBlockedBy(t, a.s, tx)
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := <-done; !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("a claim after its person was removed: %v, want no row", err)
		}
	})
}

// The states are the table's to keep, not each query's: a row in two of them
// would be a key that is both spent and good.
func TestADeviceIsInExactlyOneOfItsThreeStates(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "states")
	id, _ := a.link(t, a.person, "Mac")
	waiting, _ := a.press(t, a.person, "Next Mac")
	for name, c := range map[string]struct {
		device uuid.UUID
		set    string
	}{
		"linked, with a pass still good":      {id, `pass_hash = '\x01', challenge = '\x02', pass_expires_at = now()`},
		"linked, and signed out":              {id, `spent_key_hash = '\x03', signed_out_at = now()`},
		"linked, with nothing to say when":    {id, `last_seen_at = NULL`},
		"linked, with no key":                 {id, `key_hash = NULL`},
		"signed out by someone, still linked": {id, `signed_out_by = user_id`},
		"waiting, with a key":                 {waiting.ID, `key_hash = '\x04'`},
		"waiting, with no challenge":          {waiting.ID, `challenge = NULL`},
		"waiting for ever":                    {waiting.ID, `pass_expires_at = NULL`},
	} {
		if got := constraintName(execErr(t, a.s, `UPDATE devices SET `+c.set+` WHERE id = $1`, c.device)); got != "devices_one_state" {
			t.Errorf("a device %s: refused by %q, want devices_one_state", name, got)
		}
	}
}

func TestATeamHasOneAppChannel(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "one-app")
	agent := answeringAgent(t, a.s, a.team)
	_, _, err := a.s.CreateChannelWithBot(t.Context(),
		db.CreateChannelParams{TeamID: a.team, Provider: db.DeviceProvider, Name: "Another app"}, &db.CreateBotParams{AgentID: &agent})
	if got := constraintName(err); got != "channels_team_device_key" {
		t.Errorf("a second app channel: refused by %q (%v), want channels_team_device_key", got, err)
	}
}

// The rule is written twice, in SQL for the queries that decide whether a
// chat is posted to, and in Go for the handlers. Apart, a run would answer
// where nobody reads.
func TestReadLiveIsOneRule(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	live := 0
	for _, p := range []string{gateway.DashboardProvider, db.DeviceProvider, "slack", "telegram", "whatsapp", "custom", "devices", ""} {
		inSQL := scalar[bool](t, s, `SELECT read_live($1)`, p)
		if inSQL != db.ReadLive(p) {
			t.Errorf("%q is read live: %v in SQL, %v in Go", p, inSQL, db.ReadLive(p))
		}
		if inSQL {
			live++
		}
	}
	if live != 2 {
		t.Errorf("%d providers are read live, want the dashboard and the app", live)
	}
	// A channel's provider is never null, and a chat on no channel is asked
	// about beside it, so null must not read as yes.
	if scalar[bool](t, s, `SELECT coalesce(read_live(NULL), false)`) {
		t.Error("no provider is read live")
	}
}

// A chat read on its stream has nobody to post to: an answer queued for one
// would wait in the outbox for good.
func TestNothingIsQueuedForAChatReadLive(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "no-post")
	m, run := a.asks(t, a.person, nil, "hello")
	if run.ReplyToChannel {
		t.Error("a run in the app's chat means to post its answer")
	}
	notice := func(channel, session, message, run uuid.UUID) int64 {
		t.Helper()
		n, err := a.s.InsertNotice(t.Context(), db.InsertNoticeParams{
			TeamID: a.team, RunID: run, SessionID: session, ChannelID: channel, MessageID: message, Text: "Approved.",
		})
		if err != nil {
			t.Fatalf("InsertNotice: %v", err)
		}
		return n
	}
	if n := notice(a.channel.ID, run.SessionID, m, run.ID); n != 0 {
		t.Error("a notice was queued for the app")
	}
	reach, err := a.s.GetReplyReach(t.Context(), run.ID)
	if err != nil || !reach.Streamed || !reach.Answers || !reach.Asks {
		t.Errorf("GetReplyReach = %+v, %v; want a chat that is streamed, answers and can be asked", reach, err)
	}
	files, err := a.s.GetSessionFileReach(t.Context(), run.SessionID)
	if err != nil || !files.Streamed {
		t.Errorf("GetSessionFileReach = %+v, %v; want streamed", files, err)
	}

	// The same on Slack is posted: the rule tells the two apart.
	c := newBotConversation(t, a.s, "posts", nil, a.team)
	sm := c.says(t, a.s, "s-1", "hello")
	sr, err := c.startRunOn(t, a.s, &c.bot.ID, "hello")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	if !sr.ReplyToChannel || notice(c.channel.ID, c.session.ID, sm, sr.ID) != 1 {
		t.Error("a Slack chat is not posted to")
	}
}

func TestDevicesListNewestFirstAPageAtATime(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "lists")
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var want []uuid.UUID
	for i := range 5 {
		id, _ := a.link(t, a.person, fmt.Sprintf("Mac %d", i))
		// The second and the third were linked in the same moment, and a page
		// of two ends between them: only the tiebreak keeps the next page
		// from skipping the one it has not shown.
		at := base.Add(-time.Duration([]int{0, 1, 1, 2, 3}[i]) * time.Hour)
		exec(t, a.s, `UPDATE devices SET linked_at = $2 WHERE id = $1`, id, at)
		want = append(want, id)
	}
	a.press(t, a.person, "Not a device yet")
	slices.SortFunc(want[1:3], func(x, y uuid.UUID) int { return slices.Compare(y[:], x[:]) })

	var got []uuid.UUID
	arg := db.ListDevicesParams{ChannelID: a.channel.ID, TeamID: a.team, Statuses: []string{}, PageSize: 2}
	for range 4 {
		rows, err := a.s.ListDevices(t.Context(), arg)
		if err != nil {
			t.Fatalf("ListDevices: %v", err)
		}
		if len(rows) == 0 {
			break
		}
		for _, r := range rows {
			got = append(got, r.Device.ID)
		}
		last := rows[len(rows)-1].Device
		arg.UseCursor, arg.AfterLinkedAt, arg.AfterID = true, *last.LinkedAt, last.ID
	}
	if !slices.Equal(got, want) {
		t.Errorf("devices, page by page:\n got %v\nwant %v", got, want)
	}
}

func TestDevicesAreFoundByNameOwnerAndStatus(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "finds")
	exec(t, a.s, `UPDATE users SET email = 'sam@acme.test' WHERE id = $1`, a.person)
	priya := a.member(t, "admin")
	exec(t, a.s, `UPDATE users SET name = 'Priya_R', email = 'pr@acme.test' WHERE id = $1`, priya)
	studio, _ := a.link(t, a.person, "Studio Mac")
	old, _ := a.link(t, a.person, "Old 100% Mac")
	laptop, _ := a.link(t, priya, "Laptop")
	if _, err := a.signOut(t.Context(), old, priya, true); err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		q        string
		statuses []string
		owner    *uuid.UUID
		want     []uuid.UUID
	}{
		"everything":                     {want: []uuid.UUID{laptop, old, studio}},
		"by its name":                    {q: "studio", want: []uuid.UUID{studio}},
		"by its owner's name":            {q: "PRIYA", want: []uuid.UUID{laptop}},
		"by its owner's email":           {q: "sam@", want: []uuid.UUID{old, studio}},
		"a sign that is no wildcard":     {q: "0%", want: []uuid.UUID{old}},
		"one that is no wildcard either": {q: "a_r", want: []uuid.UUID{laptop}},
		"nobody's":                       {q: "nobody", want: nil},
		"linked":                         {statuses: []string{"linked"}, want: []uuid.UUID{laptop, studio}},
		"signed out":                     {statuses: []string{"signed_out"}, want: []uuid.UUID{old}},
		"either":                         {statuses: []string{"linked", "signed_out"}, want: []uuid.UUID{laptop, old, studio}},
		"one person's":                   {owner: &a.person, want: []uuid.UUID{old, studio}},
	} {
		if c.statuses == nil {
			c.statuses = []string{}
		}
		rows, err := a.s.ListDevices(t.Context(), db.ListDevicesParams{
			ChannelID: a.channel.ID, TeamID: a.team, Owner: c.owner, Statuses: c.statuses, Q: c.q, PageSize: 10,
		})
		if err != nil {
			t.Fatalf("%s: ListDevices: %v", name, err)
		}
		var got []uuid.UUID
		for _, r := range rows {
			got = append(got, r.Device.ID)
			if r.Device.ID == old && r.SignedOutBy != "Priya_R" {
				t.Errorf("%s: signed out by %q, want Priya_R", name, r.SignedOutBy)
			}
			if r.Device.ID == studio && (r.OwnerName != "sam@acme.test" || r.SignedOutBy != "") {
				t.Errorf("%s: owned by %q, signed out by %q", name, r.OwnerName, r.SignedOutBy)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %v\nwant %v", name, got, c.want)
		}
	}
}

// One person's chat is never another's to follow, stop or answer in: each of
// these asks whose it is, beside what it is.
func TestAPersonReachesOnlyTheirOwnChatOnTheApp(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "own")
	other := a.member(t, "admin")
	if _, err := a.s.DeviceChat(t.Context(), db.DeviceChatParams{ChannelID: a.channel.ID, UserID: a.person}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("a chat with nothing said: %v, want no row", err)
	}
	_, mine := a.asks(t, a.person, nil, "mine")
	_, theirs := a.asks(t, other, nil, "theirs")

	for who, want := range map[uuid.UUID]uuid.UUID{a.person: mine.SessionID, other: theirs.SessionID} {
		chat, err := a.s.DeviceChat(t.Context(), db.DeviceChatParams{ChannelID: a.channel.ID, UserID: who})
		if err != nil || chat.ID != want || chat.EventSeq < 1 {
			t.Errorf("DeviceChat = %+v, %v; want %s with its last event", chat, err, want)
		}
	}
	run := func(id, who uuid.UUID) error {
		_, err := a.s.DeviceRun(t.Context(), db.DeviceRunParams{RunID: id, ChannelID: a.channel.ID, UserID: who})
		return err
	}
	if err := run(mine.ID, a.person); err != nil {
		t.Errorf("their own run: %v", err)
	}
	if err := run(theirs.ID, a.person); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("another person's run: %v, want no row", err)
	}

	approval := mustAsk(t, a.s, asking(runFixture{team: a.team}, theirs.ID, theirs.ID, "call-1", "7K2F")).ID
	for who, want := range map[uuid.UUID]bool{other: true, a.person: false} {
		row, err := a.s.DeviceApproval(t.Context(), db.DeviceApprovalParams{ID: approval, ChannelID: a.channel.ID, UserID: who})
		if (err == nil) != want || err != nil && !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("the request, for its own person %v: %v", want, err)
		}
		if want && (row.SessionID != theirs.SessionID || row.Approval.ID != approval) {
			t.Errorf("DeviceApproval = %+v, want it in its chat", row)
		}
	}
}

// A stream of an answer ends when this says so. Said too early it cuts the
// answer off; said too late it never ends.
func TestAnAnswerIsWrittenUntilItsRunIsOverOrStopsForAPerson(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "still")
	m, run := a.asks(t, a.person, nil, "do it")
	still := func(arg db.StillAnsweringParams) bool {
		t.Helper()
		yes, err := a.s.StillAnswering(t.Context(), arg)
		if err != nil {
			t.Fatalf("StillAnswering: %v", err)
		}
		return yes
	}
	byMessage, byRun := db.StillAnsweringParams{MessageID: &m}, db.StillAnsweringParams{RunID: &run.ID}
	exec(t, a.s, `DELETE FROM message_asks WHERE message_id = $1`, m)
	if still(byMessage) {
		t.Error("a message that asks nobody is being answered")
	}
	askOf(t, a.s, m, run.ID)
	if !still(byMessage) {
		t.Error("a message no run has taken yet is answered already")
	}
	consume(t, a.s, run.ID, &m)

	for _, c := range []struct {
		set  string
		want bool
	}{
		{`status = 'queued'`, true},
		{`status = 'running', worker = 'w', heartbeat_at = now()`, true},
		{`status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now(), waiting_for = 'approval'`, false},
		{`status = 'waiting', waiting_since = now(), waiting_for = 'question'`, false},
		{`status = 'waiting', waiting_since = now(), waiting_for = 'sandbox'`, true},
		{`status = 'waiting', waiting_since = now(), waiting_for = 'delegates'`, true},
		{`status = 'succeeded', waiting_since = NULL, waiting_for = NULL, finished_at = now()`, false},
		{`status = 'failed', error = 'it broke'`, false},
		{`status = 'cancelled', error = NULL`, false},
	} {
		exec(t, a.s, `UPDATE runs SET `+c.set+` WHERE id = $1`, run.ID)
		if still(byMessage) != c.want || still(byRun) != c.want {
			t.Errorf("a run set to %s: answering %v by its message, %v by its id; want %v", c.set, still(byMessage), still(byRun), c.want)
		}
	}
	if still(db.StillAnsweringParams{}) {
		t.Error("nothing at all is being answered")
	}
}

// A message steered into a run at work can be taken by a delegate of it. The
// answer is still the root's: it goes on after the delegate is done.
func TestAnAnswerADelegateTookIsItsRootsToFinish(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "delegate")
	_, root := a.asks(t, a.person, nil, "do it")
	ss := a.chat(t, a.person)
	m, err := a.s.InsertMessage(t.Context(), db.InsertMessageParams{
		ChannelID: a.channel.ID, SessionID: ss.ID, UserID: a.person, ExternalID: "steer", Text: "and quickly",
	})
	if err != nil {
		t.Fatal(err)
	}
	askOf(t, a.s, m, root.ID)
	exec(t, a.s, `UPDATE runs SET status = 'running', worker = 'w1', heartbeat_at = now() WHERE id = $1`, root.ID)
	child := mustStartChild(t, a.s, root, mustCreateAgent(t, a.s, a.team, "clerk").ID, "c1")
	if n := consume(t, a.s, child.ID, &m); n != 1 {
		t.Fatalf("the delegate took %d messages, want the steer", n)
	}
	settle(t, a.s, child.ID)
	if yes, err := a.s.StillAnswering(t.Context(), db.StillAnsweringParams{MessageID: &m}); err != nil || !yes {
		t.Errorf("the delegate is done and its root is not: answering %v, %v; want yes", yes, err)
	}
	settle(t, a.s, root.ID)
	if yes, err := a.s.StillAnswering(t.Context(), db.StillAnsweringParams{MessageID: &m}); err != nil || yes {
		t.Errorf("the root is done: answering %v, %v; want no", yes, err)
	}
}

// A delegate in the background asks for a yes under its own run, and waits for
// it there while its root goes on. What comes of the yes is the root's to say,
// so an answer to it is not over as soon as it is given. It is once nothing goes
// on beneath the root but by a yes, and each run is looked at for itself: of
// two in one tree the first may wait while the second works.
func TestAnAnswerToADelegateInTheBackgroundIsItsRootsToFinish(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "background")
	m, root := a.asks(t, a.person, nil, "ship it")
	begins := func(parent db.Run, agent, call string, background bool) db.Run {
		t.Helper()
		run := mustStartChild(t, a.s, parent, mustCreateAgent(t, a.s, a.team, agent).ID, call)
		exec(t, a.s, `UPDATE runs SET background = $2 WHERE id = $1`, run.ID, background)
		return run
	}
	asks := func(run, under db.Run, code string) db.Approval {
		t.Helper()
		return mustAsk(t, a.s, asking(runFixture{team: a.team}, run.ID, under.ID, "call-"+code, code))
	}
	reads := func(asked db.Approval) { // the person can read it from here on
		t.Helper()
		if _, err := a.s.AppendBrainRunEvent(t.Context(), db.AppendBrainRunEventParams{
			RunID: root.ID, Kind: "approval_prompted", Payload: []byte(`{"approval_id": "` + asked.ID.String() + `"}`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	told := func(asked db.Approval) { // the run has acted on the answer
		t.Helper()
		if err := a.s.MarkApprovalsTold(t.Context(), []uuid.UUID{asked.ID}); err != nil {
			t.Fatal(err)
		}
	}
	reported := func(run db.Run) {
		t.Helper()
		exec(t, a.s, `UPDATE runs SET told_at = now() WHERE id = $1`, run.ID)
	}
	parked := func() {
		t.Helper()
		exec(t, a.s, `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now(), waiting_for = 'delegates' WHERE id = $1`, root.ID)
	}

	shipper := begins(root, "shipper", "c1", true)
	ship := asks(shipper, shipper, "7K2F")
	parked()
	still := func(when string, want bool) {
		t.Helper()
		for by, arg := range map[string]db.StillAnsweringParams{"the request": {RunID: &ship.RootRunID}, "the words": {MessageID: &m}} {
			if yes, err := a.s.StillAnswering(t.Context(), arg); err != nil || yes != want {
				t.Errorf("%s, by %s: answering %v, %v; want %v", when, by, yes, err, want)
			}
		}
	}
	still("while it asks, and the person cannot read it yet", true)
	reads(ship)
	still("while it waits for the yes, and its root for it", false)
	exec(t, a.s, `UPDATE approvals SET expires_at = now() - interval '1 second' WHERE id = $1`, ship.ID)
	still("once its time is over, which it is yet to be told", true)
	exec(t, a.s, `UPDATE approvals SET expires_at = now() + interval '1 hour' WHERE id = $1`, ship.ID)

	exec(t, a.s, `UPDATE runs SET status = 'running', worker = 'w1', heartbeat_at = now(), waiting_since = NULL, waiting_for = NULL WHERE id = $1`, root.ID)
	still("while its root writes on", true)
	parked()

	packer := begins(shipper, "packer", "c2", false)
	still("while a delegate of its own works beside the wait", true)
	pack := asks(packer, shipper, "8M3G")
	still("while that one asks as well, and they cannot read that yet", true)
	reads(pack)
	still("while both wait", false)
	approve(t, a.s, ship)
	still("once one of the two has its yes", true)
	told(ship)
	still("once that is done, and it waits for its delegate alone", false)
	approve(t, a.s, pack)
	told(pack)
	still("once the delegate goes on", true)
	settle(t, a.s, packer.ID)
	still("once it goes on by itself", true)

	sign := asks(shipper, shipper, "9N4H")
	reads(sign)
	clerk := begins(root, "clerk", "c3", true)
	still("while another delegate of the root works", true)
	reads(asks(clerk, clerk, "3Q6K")) // left open by a worker that was lost
	settle(t, a.s, clerk.ID)
	still("once that one is done, and its report is not read", true)
	reported(clerk)
	still("once it is", false)
	if n, err := a.s.CancelPendingApproval(t.Context(), sign.ID, a.team); err != nil || n != 1 {
		t.Fatalf("CancelPendingApproval = %d, %v", n, err)
	}
	seal := asks(shipper, shipper, "2P5J")
	reads(seal)
	still("while it waits again, and an earlier request was taken back", false)

	approve(t, a.s, seal)
	told(seal)
	settle(t, a.s, shipper.ID)
	reported(shipper)
	still("once all are done, and their root is not", true)
	settle(t, a.s, root.ID)
	still("once its root is done", false)
}

// A stream of a chat may begin in the middle of a run, and only a run's first
// event says whose it is. So it is told who was at work then: each run that
// had begun and was not over, one done for another among them. What begins
// after says so itself, however long ago the stream begins.
func TestWhoWasAtWorkWhenAStreamBegins(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "under-way")
	begins := func(run uuid.UUID) {
		t.Helper()
		exec(t, a.s, `UPDATE runs SET status = 'running', worker = 'w1', heartbeat_at = now() WHERE id = $1`, run)
		if _, err := a.s.AppendRunEvent(t.Context(), db.AppendRunEventParams{RunID: run, Kind: "started", Payload: []byte(`{}`), Worker: "w1"}); err != nil {
			t.Fatal(err)
		}
	}
	chat := a.chat(t, a.person).ID
	now := func() int64 { return scalar[int64](t, a.s, `SELECT event_seq FROM sessions WHERE id = $1`, chat) }
	want := func(after int64, when string, runs ...uuid.UUID) {
		t.Helper()
		got, err := a.s.ListRunsUnderWay(t.Context(), db.ListRunsUnderWayParams{SessionID: chat, After: after})
		if err != nil {
			t.Fatalf("ListRunsUnderWay: %v", err)
		}
		var ids []uuid.UUID
		for _, r := range got {
			ids = append(ids, r.ID)
		}
		if !slices.Equal(ids, runs) {
			t.Errorf("%s: %v, want %v", when, ids, runs)
		}
	}

	beginning := now()
	_, over := a.asks(t, a.person, nil, "over before")
	begins(over.ID)
	endRun(t, a.s, over.ID, "succeeded")
	_, long := a.calls(t, a.coder(t).ID, a.person, nil, "a long job")
	begins(long.ID)
	part := uuid.New()
	exec(t, a.s, `
		INSERT INTO runs (id, team_id, session_id, root_run_id, parent_run_id, parent_tool_call, depth, agent_id, agent_name, input, hub, reply_to_channel, status)
		SELECT $2, team_id, session_id, id, id, 'call-1', 1, agent_id, 'research', 'x', false, false, 'queued' FROM runs WHERE id = $1`, long.ID, part)
	begins(part)
	other := a.member(t, "member")
	_, theirs := a.asks(t, other, nil, "in another chat")
	begins(theirs.ID)

	then := now()
	want(then, "two at work", long.ID, part)
	_, next := a.asks(t, a.person, nil, "said now")
	want(now(), "one that has not begun", long.ID, part)
	begins(next.ID)
	want(then, "one that began since", long.ID, part)
	want(now(), "once it has begun", long.ID, part, next.ID)
	endRun(t, a.s, part, "succeeded")
	endRun(t, a.s, long.ID, "succeeded")
	want(then, "both over since", long.ID, part)
	want(now(), "both over", next.ID)
	want(beginning, "from the beginning")

	got, err := a.s.ListRunsUnderWay(t.Context(), db.ListRunsUnderWayParams{SessionID: chat, After: then})
	if err != nil || len(got) != 2 || got[0].AgentName != "coder" || got[0].ParentRunID != nil ||
		got[1].AgentName != "research" || got[1].ParentRunID == nil || *got[1].ParentRunID != long.ID {
		t.Errorf("%+v (%v), want coder, and research for it", got, err)
	}
}

func TestAPersonsAppChannelsAreThoseOfTheirLiveTeams(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	b := newApp(t, s, "Beta")
	a := newApp(t, s, "alpha")
	gone := newApp(t, s, "gone")
	for _, x := range []app{a, gone} {
		addMember(t, s, x.team, b.person, "member")
	}
	newApp(t, s, "not theirs")
	addMember(t, s, mustCreate(t, s, "no app").ID, b.person, "member")
	exec(t, s, `UPDATE teams SET deleted_at = now() WHERE id = $1`, gone.team)
	exec(t, s, `INSERT INTO roles (name, description) VALUES ('watcher', 'reads only')`)
	exec(t, s, `UPDATE team_members SET role = 'watcher' WHERE team_id = $1 AND user_id = $2`, b.team, b.person)

	rows, err := s.ListDeviceChannels(t.Context(), b.person)
	if err != nil {
		t.Fatalf("ListDeviceChannels: %v", err)
	}
	if len(rows) != 2 || rows[0].ID != a.channel.ID || rows[1].ID != b.channel.ID {
		t.Fatalf("channels = %+v, want alpha's then Beta's", rows)
	}
	if !rows[0].MayLink || rows[1].MayLink {
		t.Errorf("may link: alpha %v, Beta %v; want only where their role may start runs", rows[0].MayLink, rows[1].MayLink)
	}
}

func TestWhoAnswersOnAnAppChannelIsListedWithoutAWordFirst(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "answers")
	a.coder(t)
	elsewhere := newApp(t, a.s, "answers-elsewhere")

	rows, err := a.s.ListDeviceBots(t.Context(), []uuid.UUID{a.channel.ID})
	if err != nil {
		t.Fatalf("ListDeviceBots: %v", err)
	}
	if len(rows) != 2 || rows[0].Bot.TriggerWord != nil || rows[0].AgentName != "answerer" ||
		rows[1].AgentName != "coder" || deref(rows[1].Bot.TriggerWord) != "Coder" {
		t.Errorf("bots = %+v, want the one with no word, then Coder", rows)
	}
	both, err := a.s.ListDeviceBots(t.Context(), []uuid.UUID{a.channel.ID, elsewhere.channel.ID})
	if err != nil || len(both) != 3 {
		t.Errorf("on two channels: %d bots, %v; want 3", len(both), err)
	}
}

// Whom a person is talking with is whoever they spoke to last, or who asked
// them something or answered since, if that was a moment ago. Too long ago, by
// someone else or in another chat, it is nobody.
func TestWhomAPersonIsTalkingWith(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "talks")
	bot := a.coder(t)
	coder := *bot.AgentID
	with := func(who uuid.UUID) uuid.UUID {
		t.Helper()
		agent, err := a.s.DeviceTalksWith(t.Context(), a.chat(t, who).ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("DeviceTalksWith: %v", err)
		}
		return agent
	}
	want := func(agent uuid.UUID, when string) {
		t.Helper()
		if got := with(a.person); got != agent {
			t.Errorf("%s: talking with %s, want %s", when, got, agent)
		}
	}
	want(uuid.Nil, "before anything was said")

	first, helped := a.asks(t, a.person, nil, "What is on today?")
	helper := *helped.AgentID
	want(helper, "just asked")
	m, run := a.calls(t, bot.ID, a.person, nil, "Coder, deploy it")
	want(coder, "asked after the other")

	// Coder works for an hour, and the other was done six minutes ago.
	exec(t, a.s, `UPDATE messages SET received_at = now() - interval '1 hour'`)
	exec(t, a.s, `UPDATE runs SET status = 'succeeded', finished_at = now() - interval '6 minutes' WHERE id = $1`, helped.ID)
	want(uuid.Nil, "nobody spoke for five minutes")
	more := a.says(t, a.person, nil, "and the docs")
	want(uuid.Nil, "said to nobody")
	askOf(t, a.s, more, run.ID)
	want(coder, "told more, which it has yet to read")
	exec(t, a.s, `UPDATE messages SET received_at = now() - interval '1 hour'`)
	want(uuid.Nil, "that was long ago too")

	for _, c := range []struct{ when, change, back string }{
		{
			"it asked them something a minute ago",
			`INSERT INTO questions (team_id, run_id, root_run_id, session_id, call_id, question, expires_at, created_at)
			 SELECT team_id, id, id, session_id, 'c1', 'To staging?', now() + interval '1 hour', now() - interval '1 minute' FROM runs WHERE id = '` + run.ID.String() + `'`,
			`UPDATE questions SET created_at = now() - interval '6 minutes'`,
		},
		{
			"it asked for their yes a minute ago",
			`INSERT INTO approvals (team_id, run_id, root_run_id, call_id, tool, class, arguments, summary, code, requested_for, expires_at, created_at)
			 SELECT team_id, id, id, 'c2', 'deploy', 'write', '{}', 'to staging', '7K2F', user_id, now() + interval '1 hour', now() - interval '1 minute' FROM runs WHERE id = '` + run.ID.String() + `'`,
			`UPDATE approvals SET created_at = now() - interval '6 minutes'`,
		},
		{"it answered a minute ago", `UPDATE runs SET status = 'succeeded', finished_at = now() - interval '1 minute' WHERE id = '` + run.ID.String() + `'`, `SELECT 1`},
	} {
		exec(t, a.s, c.change)
		want(coder, c.when)
		exec(t, a.s, c.back)
	}

	if got := with(a.member(t, "member")); got != uuid.Nil {
		t.Errorf("another person talks with %s", got)
	}
	exec(t, a.s, `UPDATE runs SET finished_at = now() - interval '10 seconds' WHERE id = $1`, helped.ID)
	want(helper, "the other answered since")
	exec(t, a.s, `UPDATE runs SET parent_run_id = $2, root_run_id = $2, depth = 1, parent_tool_call = 'call-1' WHERE id = $1`, helped.ID, run.ID)
	want(coder, "that was only a delegate")

	// One that waits for them is whom they answer, however long it waits, and
	// however much was said since. Whoever spoke a moment ago goes first.
	exec(t, a.s, `UPDATE runs SET finished_at = now() - interval '6 minutes' WHERE status = 'succeeded'`)
	want(uuid.Nil, "nobody spoke for five minutes, once more")
	_, waits := a.calls(t, bot.ID, a.person, nil, "Coder, ship it")
	exec(t, a.s, `UPDATE messages SET received_at = now() - interval '1 hour'`)
	exec(t, a.s, `UPDATE runs SET status = 'waiting', waiting_since = now(), created_at = now() - interval '1 hour', waiting_for = 'delegates' WHERE id = $1`, waits.ID)
	exec(t, a.s, `
		INSERT INTO questions (team_id, run_id, root_run_id, session_id, call_id, question, expires_at, created_at)
		SELECT team_id, id, id, session_id, 'c1', 'To staging?', now() + interval '1 hour', now() - interval '6 minutes' FROM runs WHERE id = $1`, waits.ID)
	want(uuid.Nil, "it waits for others")
	var since uuid.UUID
	for range 20 { // as many as are looked at
		_, run := a.asks(t, a.person, nil, "and this?")
		settle(t, a.s, run.ID)
		since = run.ID
	}
	exec(t, a.s, `UPDATE messages SET received_at = now() - interval '1 hour'`)
	exec(t, a.s, `UPDATE runs SET finished_at = now() - interval '6 minutes' WHERE status = 'succeeded'`)
	for _, made := range []string{"now", "an hour ago"} { // one of the newest, and not
		exec(t, a.s, `UPDATE runs SET waiting_for = 'approval', created_at = CASE $2 WHEN 'now' THEN now() ELSE now() - interval '1 hour' END WHERE id = $1`, waits.ID, made)
		want(uuid.Nil, "it waits for their yes, which words about something else would cancel, made "+made)
		exec(t, a.s, `UPDATE runs SET waiting_for = 'question' WHERE id = $1`, waits.ID)
		want(coder, "its question waits for them, made "+made)
	}
	for _, over := range []string{"cancelled", "failed"} { // the newest, and it keeps what it waited for
		exec(t, a.s, `UPDATE runs SET status = $2, created_at = now(), finished_at = now() - interval '6 minutes', error = CASE $2 WHEN 'failed' THEN 'its model is down' END WHERE id = $1`, waits.ID, over)
		want(uuid.Nil, "the one that asked is "+over)
	}
	exec(t, a.s, `UPDATE runs SET status = 'waiting', created_at = now() - interval '1 hour', finished_at = NULL, error = NULL WHERE id = $1`, waits.ID)
	exec(t, a.s, `UPDATE runs SET finished_at = now() - interval '10 seconds' WHERE id = $1`, since)
	want(helper, "though it waits, the other answered a moment ago")

	for message, agent := range map[uuid.UUID]uuid.UUID{first: helper, m: coder, more: coder} {
		if asked, err := a.s.DeviceMessageAsked(t.Context(), message); err != nil || asked != agent {
			t.Errorf("message %s asked %s (%v), want %s", message, asked, err, agent)
		}
	}
	if asked, err := a.s.DeviceMessageAsked(t.Context(), a.says(t, a.person, nil, "hm")); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a message that asked nobody asked %s (%v)", asked, err)
	}
}

// Its channel gone, a device has nowhere to speak, and its key opens nothing.
func TestDeletingTheAppChannelTakesItsDevices(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "deletes")
	id, key := a.link(t, a.person, "Mac")
	m, _ := a.asks(t, a.person, &id, "hello")
	if got := scalar[uuid.UUID](t, a.s, `SELECT device_id FROM messages WHERE id = $1`, m); got != id {
		t.Fatalf("the message was said on %s, want %s", got, id)
	}
	if err := a.s.DeleteChannel(t.Context(), a.channel.ID); err != nil {
		t.Fatalf("DeleteChannel: %v", err)
	}
	if a.opens(t, key) || scalar[int](t, a.s, `SELECT count(*) FROM devices`) != 0 {
		t.Error("a device outlived its channel")
	}
}

// A person deleted takes their devices, while what was said on one stays
// said: a message outlives the computer it came from.
func TestWhatWasSaidOnADeviceOutlivesIt(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "outlives")
	id, _ := a.link(t, a.person, "Mac")
	m, _ := a.asks(t, a.person, &id, "hello")
	exec(t, a.s, `DELETE FROM devices WHERE id = $1`, id)
	if got := scalar[*uuid.UUID](t, a.s, `SELECT device_id FROM messages WHERE id = $1`, m); got != nil {
		t.Errorf("the message names %v, a device that is gone", got)
	}
}
