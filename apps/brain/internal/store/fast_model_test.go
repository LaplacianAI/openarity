package store

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Only the team's app has a fast model. A run on somebody's computer finds that of its own
// channel, one that is on none finds nothing, and an edit of something else leaves it.
func TestAFastModelIsItsChannels(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a, other := newApp(t, s, "fast"), newApp(t, s, "slow")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	theirs, _ := other.link(t, other.person, "Mac")
	slow := other.works(t, other.person, theirs)
	set := func(channel, team uuid.UUID, set bool, name *string) (db.Channel, error) {
		ch, _, err := s.UpdateChannelAndBot(t.Context(), db.UpdateChannelParams{ID: channel, TeamID: team, SetFastModel: set, FastModel: name}, db.UpdateBotParams{})
		return ch, err
	}
	reads := func(run uuid.UUID, want string) {
		t.Helper()
		got, err := s.FastModelOfRun(t.Context(), run)
		if err != nil || (got == nil) != (want == "") || got != nil && *got != want {
			t.Errorf("run %s has %v, %v, want %q", run, got, err, want)
		}
	}
	reads(run.ID, "")
	quick := "quick-one"
	if ch, err := set(a.channel.ID, a.team, true, &quick); err != nil || ch.FastModel == nil || *ch.FastModel != quick {
		t.Fatalf("it is set to %v, %v", ch.FastModel, err)
	}
	reads(run.ID, quick)
	reads(slow.ID, "")
	if _, err := set(a.channel.ID, a.team, false, nil); err != nil {
		t.Fatal(err)
	}
	reads(run.ID, quick)
	if _, err := set(a.channel.ID, a.team, true, nil); err != nil {
		t.Fatal(err)
	}
	reads(run.ID, "")
	if _, err := s.FastModelOfRun(t.Context(), uuid.New()); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a run that is on no computer: %v", err)
	}
	slack := mustCreateChannel(t, s, a.team, "slack", "Acme")
	blank := " "
	for name, c := range map[string]struct {
		channel uuid.UUID
		model   *string
	}{"a channel without computers": {slack.ID, &quick}, "a name of nothing": {a.channel.ID, &blank}} {
		if _, err := set(c.channel, a.team, true, c.model); err == nil {
			t.Errorf("%s: it was taken", name)
		}
	}
}
