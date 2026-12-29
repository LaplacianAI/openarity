package understand

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// eyes is a small model that knows what is on a picture by its bytes, or passes over all of them.
type eyes struct {
	blind bool
	err   error
	takes time.Duration
	asked int
	state Facts
}

func (e *eyes) Ask(ctx context.Context, state Facts, q Question) (map[string]float64, error) {
	e.asked, e.state = e.asked+1, state
	select {
	case <-time.After(e.takes):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	how := .02
	if !e.blind && (bytes.Equal(q.Pictures[0], triedYes) || string(q.Pictures[0]) == "publish") {
		how = .94
	}
	return map[string]float64{Yes: how, No: 1 - how}, e.err
}

// A model that takes no pictures says of any that it is harmless. So it is tried with two that are
// known, once, and once more as it is another model.
func TestAJudgeThatSees(t *testing.T) {
	t.Parallel()
	changed := make(chan struct{})
	m := &eyes{}
	j := &Judge{Model: m, Changed: func() <-chan struct{} { return changed }}
	app := act.App{Name: "Figma"}
	for spot, want := range map[string]bool{"publish": true, "a ball": false} {
		if is, err := j.RiskyAt(t.Context(), app, []byte(spot)); is != want || err != nil {
			t.Errorf("%s: %v, %v", spot, is, err)
		}
	}
	if m.asked != 4 || len(m.state) != 1 || m.state[0].Is != "Figma" {
		t.Errorf("it was asked %d times, and told %v; want twice to try it, and the app alone", m.asked, m.state)
	}
	m.blind = true
	was := changed
	changed = make(chan struct{})
	close(was)
	for range 2 {
		if is, err := j.RiskyAt(t.Context(), app, []byte("publish")); is || !errors.Is(err, errBlind) {
			t.Errorf("one that takes none says %v, %v", is, err)
		}
	}
	if m.asked != 6 {
		t.Errorf("it was asked %d times, want two more to try it", m.asked)
	}
}

// What went wrong as it was tried tells nothing of the model, so it is tried again.
func TestAJudgeThatCannotBeTried(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		m := &eyes{err: errors.New("not there yet")}
		j := &Judge{Model: m}
		if _, err := j.RiskyAt(t.Context(), act.App{}, []byte("a ball")); !errors.Is(err, m.err) {
			t.Errorf("it says %v", err)
		}
		m.err, m.takes = nil, time.Hour
		began := time.Now()
		if _, err := j.RiskyAt(t.Context(), act.App{}, []byte("a ball")); err == nil || time.Since(began) > 3*seesIn {
			t.Errorf("after %s: %v", time.Since(began), err)
		}
		m.takes = 0
		if is, err := j.RiskyAt(t.Context(), act.App{}, []byte("a ball")); is || err != nil {
			t.Errorf("then it says %v, %v", is, err)
		}
	})
}
