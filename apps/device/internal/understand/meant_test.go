package understand

import (
	"context"
	"errors"
	"testing"
	"time"
)

type weighing func(context.Context) (map[string]float64, error)

func (w weighing) Ask(ctx context.Context, _ Facts, _ Question) (map[string]float64, error) {
	return w(ctx)
}

// What is clearly asked for goes out whatever the model says of it, and so does what nobody can
// tell of: words that are lost are worse than words too many.
func TestWhatIsMeantForAnAgent(t *testing.T) {
	t.Parallel()
	how := func(yes float64) Model {
		return weighing(func(context.Context) (map[string]float64, error) {
			return map[string]float64{Yes: yes, No: 1 - yes}, nil
		})
	}
	for _, c := range []struct {
		name, said string
		by         Model
		busy, want bool
	}{
		{"a greeting", "Yeah. Hi.", how(.01), false, false},
		{"a question", "Did the build pass?", how(.88), false, true},
		{"what they open", "Open Google Chrome.", how(0), false, true},
		{"what they point at", "The second one.", how(.27), false, true},
		{"whom they answer", "Reply to Priya that Friday works.", how(.39), false, true},
		{"what is quick", "Stop.", how(0), false, true},
		{"another turn while one works", "No, wait, Saturday.", how(.28), true, true},
		{"the same with nobody at work", "No, wait, wait.", how(.28), false, false},
		{"a greeting while one works", "Yeah. Hi.", how(.01), true, false},
		{"with no model", "Yeah. Hi.", nil, false, true},
		{"with one that fails", "Yeah. Hi.", weighing(func(context.Context) (map[string]float64, error) { return nil, errors.New("away") }), false, true},
		{"with one that says nothing", "Yeah. Hi.", weighing(func(context.Context) (map[string]float64, error) { return nil, nil }), false, true},
		{"with one that is slow", "Yeah. Hi.", weighing(func(ctx context.Context) (map[string]float64, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(20 * time.Second):
				return map[string]float64{Yes: 0}, nil
			}
		}), false, true},
	} {
		if got := (Meant{c.by}).Is(t.Context(), c.said, c.busy); got != c.want {
			t.Errorf("%s: %q is meant: %v, want %v", c.name, c.said, got, c.want)
		}
	}
}

// Only another place turns round where something is. What else begins so is a wish of its own.
func TestWhatIsElsewhere(t *testing.T) {
	t.Parallel()
	for said, want := range map[string]bool{
		"Oh no! Open it from Google Chrome.": true, "No, in the browser": true, "no, no, in Notes.": true, "Actually, in Chrome": true, "sorry, wait, I meant my calendar": true, "No, the other one": true, "No, use that with the site": true, "No, on the site": true,
		"Actually, show me the frobs": false, "No, in Mail, and tell Priya": false, "Wait, my report needs more work": false, "no": false, "No, not now": false, "in the browser": false, "": false, "Actually, open the board": false,
	} {
		if got := Elsewhere(said); got != want {
			t.Errorf("%q: %v, want %v", said, got, want)
		}
	}
}

func TestWhatTurnsItRound(t *testing.T) {
	t.Parallel()
	for said, want := range map[string]bool{
		"Oh no! Open it from Google Chrome.": true, "No, my calendar": true, "sorry, wait, the other one": true, "Actually, in Chrome": true,
		"Oh, can you see my screen?": false, "Okay, open Notes": false, "Open my mail": false, "": false, "now open it": false,
	} {
		if got := Corrects(said); got != want {
			t.Errorf("%q: %v, want %v", said, got, want)
		}
	}
}
