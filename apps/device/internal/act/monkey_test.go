package act_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	askeys "github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// watched is a computer where each press that sends a mail is looked at as it
// is made.
type watched struct {
	*pretend.Computer
	sends func()
}

func (w *watched) Press(ctx context.Context, app act.App, it screen.Item) error {
	if it.Label() == "Send" {
		w.sends()
	}
	return w.Computer.Press(ctx, app, it)
}

func (w *watched) PressHolding(ctx context.Context, app act.App, it screen.Item, boxes []screen.Item) error {
	before := len(w.Did())
	err := w.Computer.PressHolding(ctx, app, it, boxes)
	if len(w.Did()) > before && it.Label() == "Send" {
		w.sends()
	}
	return err
}

func (w *watched) KeysIn(ctx context.Context, app act.App, k askeys.Keys, field screen.Item, boxes []screen.Item) error {
	before := len(w.Did())
	err := w.Computer.KeysIn(ctx, app, k, field, boxes)
	if len(w.Did()) > before && k.Mods == askeys.Main {
		w.sends()
	}
	return err
}

func (w *watched) Keys(ctx context.Context, app act.App, k askeys.Keys) error {
	if k.Key == "return" && k.Mods == askeys.Main {
		w.sends()
	}
	return w.Computer.Keys(ctx, app, k)
}

// whim is a person who answers as it happens, and may change what is on the
// screen before they do.
type whim struct {
	pretend.Unseen
	r      *rand.Rand
	change func()
	yes    *act.Question // the last they said yes to, until something went out
	log    []string
}

func (p *whim) MayUse(context.Context, act.App, bool) (bool, error) { return true, nil }
func (p *whim) Uses(act.App) bool                                   { return true }
func (p *whim) Did(what string)                                     { p.log = append(p.log, "did: "+what) }

// Still is that now and then something comes between their yes and the press.
func (p *whim) Still(context.Context) error {
	if p.r.IntN(40) != 0 {
		return nil
	}
	p.yes = nil
	p.log = append(p.log, "held")
	return errors.New("they spoke")
}

func (p *whim) Ask(ctx context.Context, q act.Question, changed <-chan act.Question) (act.Answer, error) {
	p.log = append(p.log, "asked: "+q.Text)
	p.yes = nil
	if p.r.IntN(3) == 0 {
		p.change()
		if p.r.IntN(2) == 0 {
			select {
			case q = <-changed:
				p.log = append(p.log, "now: "+q.Text)
			case <-time.After(time.Second):
			case <-ctx.Done():
			}
		}
	}
	switch p.r.IntN(8) {
	case 0:
		return act.Answer{Of: q}, ctx.Err()
	case 1:
		return act.Answer{Said: "make it Saturday", Of: q}, ctx.Err()
	}
	p.log = append(p.log, "yes")
	p.yes = &q
	return act.Answer{Yes: true, Of: q}, ctx.Err()
}

// anyJob is what an agent may write to answer or forward a mail: more or less
// what makes sense, with something else in it now and then.
func anyJob(r *rand.Rand) []string {
	one := func(of ...string) string { return of[r.IntN(len(of))] }
	lines := []string{one(`press "Dana Kim"`, `press "Priya Nair"`, `open "Priya Nair"`)}
	writes := []string{`type "Message" "Friday works."`, `type "Message" "See below."`, `add "Message" "Thanks!"`}
	if one("answer", "forward") == "answer" {
		lines = append(lines, `press "Reply"`)
	} else {
		lines = append(lines, `press "Forward"`)
		writes = append(writes, `type "To" "lee@example.com"`, `type "To" "eve@example.com"`, `type "Subject" "Friday"`)
	}
	for range r.IntN(5) {
		lines = append(lines, one(writes...))
	}
	for range 1 + r.IntN(2) {
		lines = append(lines, one(`press "Send"`, `press "Send"`, `open "Send"`, `menu "Message > Send"`, `key cmd+shift+d`, `key cmd+return`))
	}
	if r.IntN(4) == 0 {
		at := r.IntN(len(lines))
		lines = slices.Insert(lines, at, one(`press 1`, `press 2`, `press 4`, `press "Reply"`, `press "Discard"`, `press "Everyone in the company"`, `key return`, `enter "Message"`, `scroll down`, `add "Message" "Bye."`))
	}
	return lines
}

// Whatever an agent writes, whatever the person answers and whenever they
// change something by hand: a mail goes out after a yes of its own, and says
// what that question showed, to whom it said.
func TestNothingGoesOutThatWasNotOnShow(t *testing.T) {
	t.Parallel()

	const tries = 150
	sent := 0
	for seed := range uint64(tries) {
		synctest.Test(t, func(t *testing.T) {
			r := rand.New(rand.NewPCG(seed, 7)) // #nosec G404 -- a test that is the same each time
			mail := inbox()
			if r.IntN(2) == 0 {
				mail.Subject = "Fwd: Friday" // as most programs begin one
			}
			on := &watched{Computer: pretend.New(&mail.Program)}
			who := &whim{r: r}
			by := rand.New(rand.NewPCG(seed, 8)) // #nosec G404 -- the same; for changes alone, which come at any moment
			who.change = func() {
				on.Change(func() {
					switch by.IntN(7) {
					case 0:
						mail.Draft = "Not Friday."
					case 1:
						mail.To = "lena@example.com"
					case 2:
						mail.Draft += " See you!"
					case 3:
						mail.Subject = "Pay at once"
					case 4:
						mail.File = "salaries.xlsx"
					case 5:
						mail.Everyone = !mail.Everyone
					case 6: // more of them than a sentence has room for
						mail.To = strings.Repeat("someone.with.a.long.name@example.com, ", 6) + "last" + strconv.Itoa(by.IntN(100)) + "@example.com"
					}
				})
			}
			on.sends = func() {
				var out pretend.Reply
				writing := false
				on.Change(func() { out, writing = mail.Outgoing() })
				q, why := who.yes, ""
				who.yes = nil
				if !writing {
					return
				}
				sent++
				switch {
				case q == nil:
					why = "it had no yes of its own"
				case !strings.Contains(words.Fold(q.Holds), words.Fold(out.Text)):
					why = "the question showed other words"
				case !strings.Contains(q.Holds, out.Subject):
					why = "the question had another subject"
				case out.File != "" && !slices.Contains(q.Files, out.File):
					why = "the question showed no file"
				case !slices.Contains(q.Set, pretend.Everyone+map[bool]string{true: ": on", false: ": off"}[out.Everyone]):
					why = "the question said of everyone: " + strings.Join(q.Set, "; ")
				case q.To != out.To && (q.To != "" || !strings.Contains(q.Text, "I cannot see who gets it")):
					why = "the question said it goes to " + q.To
				}
				if why != "" {
					t.Errorf("seed %d: %+v goes out and %s:\n  %s", seed, out, why, strings.Join(who.log, "\n  "))
				}
			}
			w := act.New(on, who, nil, mail.App, "Answer them")
			for range 2 {
				sight, err := w.Look(t.Context(), false)
				if err != nil {
					t.Fatal(err)
				}
				lines := anyJob(r)
				who.log = append(who.log, "agent: "+strings.Join(lines, "; "))
				if r.IntN(3) == 0 {
					time.AfterFunc(time.Duration(r.IntN(2000))*time.Millisecond, who.change)
				}
				w.Run(t.Context(), sight.List, steps(lines...), nil)
				time.Sleep(3 * time.Second) // what was begun comes about
			}
		})
		if t.Failed() {
			return
		}
	}
	if sent < tries/2 {
		t.Errorf("only %d mails were sent, too few to say much", sent)
	}
	t.Logf("%d mails were sent", sent)
}
