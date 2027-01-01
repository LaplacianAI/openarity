package shell

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

func (s *Shell) shownAlone() Alone {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.now.Alone == nil {
		return Alone{}
	}
	return *s.now.Alone
}

// What is watched and what begins at a time stands in the settings, with how the last look went, or why it is off.
func TestWhatItDoesAloneIsShown(t *testing.T) {
	t.Parallel()
	at, _ := atDesk()
	if at.now.Alone != nil {
		t.Error("it shows a list before one is known")
	}
	l := at.looksAt()
	w := func(id, why string, every int) agents.Watcher {
		return agents.Watcher{ID: id, Name: "W" + id, Place: "Mail", Every: every, Paused: why != "", Why: why}
	}
	all := []agents.Watcher{w("1", "", 60), w("2", "", 90), w("3", "found", 60), w("4", "by_person", 60), w("5", "", 7200)}
	l.Knows(all)
	at.Knows([]agents.Scheduled{{ID: "s", Name: "Report", Agent: "Max", Next: time.Now().Add(-time.Minute)}, {ID: "p", Name: "Old", Paused: true}})
	l.lookedAt("1", nil)
	l.lookedAt("2", fmt.Errorf("mail: %w", act.ErrClosed))
	l.lookedAt("5", errors.New("the window is private"))
	is := at.shownAlone()
	last := "last look " + at.alone.seen["1"].Format("15:04")
	equal(t, "watched", is.Watches, []Set{
		{"1", "W1", "Mail, every minute, " + last, true},
		{"2", "W2", "Mail, every 90 seconds, not open now", true},
		{"3", "W3", "Mail, found it. Switch it on to look again", false},
		{"4", "W4", "Mail, off", false},
		{"5", "W5", "Mail, every 2 hours, it can’t look now: the window is private", true},
	})
	if len(is.Times) != 2 || is.Times[0].Name != "Report" || !is.Times[0].On || is.Times[1] != (Set{"p", "Old", "off", false}) {
		t.Errorf("at a time: %+v", is.Times)
	}
	l.lookedAt("2", nil)
	if got := at.shownAlone().Watches[1].Text; got != "Mail, every 90 seconds, last look "+at.alone.seen["2"].Format("15:04") {
		t.Errorf("once it is seen again: %s", got)
	}
	at.change(func() { at.now.Linked, at.now.Alone = nil, nil })
	l.lookedAt("1", nil)
	if at.now.Alone != nil {
		t.Error("signed out it is shown still")
	}
}

func TestWhenItIsNext(t *testing.T) {
	t.Parallel()
	now := time.Date(2027, 1, 1, 22, 30, 0, 0, time.UTC) // a Friday
	for want, at := range map[string]time.Time{
		"today at 23:00": now.Add(30 * time.Minute), "tomorrow at 00:30": now.Add(2 * time.Hour), "Monday at 09:00": time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC),
		"Thursday at 09:00": time.Date(2027, 1, 7, 9, 0, 0, 0, time.UTC), "8 January at 09:00": time.Date(2027, 1, 8, 9, 0, 0, 0, time.UTC),
		"today at 21:00": now.Add(-90 * time.Minute), "31 December at 21:00": now.Add(-25*time.Hour - 30*time.Minute),
	} {
		if got := nextOn(at, now); got != want {
			t.Errorf("%v is %s, want %s", at, got, want)
		}
	}
}

// A switch in the settings goes to the team's server, and the list is read again. What the server refuses they are told.
//
//nolint:paralleltest // the key store is the process's
func TestTheySwitchOneOff(t *testing.T) {
	s := newTeam(t, func(*run) {})
	s.looksFor = []agents.Watcher{{ID: "w", Name: "Mails", Source: "window", Place: "Mail", Every: 60}}
	s.due = []agents.Scheduled{{ID: "s", Name: "Report", Next: time.Now().Add(time.Hour)}}
	a := starts(t, s, nil)
	is := func(what string, watches, times bool) {
		t.Helper()
		a.until(what, func(now Shows) bool {
			return now.Alone != nil && len(now.Alone.Watches) == 1 && len(now.Alone.Times) == 1 && now.Alone.Watches[0].On == watches && now.Alone.Times[0].On == times
		})
	}
	is("both are on", true, true)
	a.does(Does{Do: DoWatches, By: "w"})
	is("one is off", false, true)
	a.does(Does{Do: DoBegins, By: "s"})
	is("both are off", false, false)
	a.does(Does{Do: DoWatches, By: "w", Yes: true})
	is("one is on again", true, false)
	a.does(Does{Do: DoWatches, By: "none", Yes: true})
	a.until("they are told that it is not there", says("No such thing here."))
}
