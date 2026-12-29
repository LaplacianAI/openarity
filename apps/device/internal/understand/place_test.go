package understand

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// wanted is a sentence, the place that it is to open if any, and what qev-0.8b said as it was asked
// of that. They were all written before the first of them was asked.
type wanted struct {
	Said   string
	Place  Place
	Likely map[string]float64
}

func wishes(t *testing.T) (all []wanted) {
	t.Helper()
	f, err := os.Open("testdata/places.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	for lines := bufio.NewScanner(f); lines.Scan(); {
		var w wanted
		if err := json.Unmarshal(lines.Bytes(), &w); err != nil {
			t.Fatal(err)
		}
		all = append(all, w)
	}
	if len(all) != 150 {
		t.Fatalf("%d sentences, want 150", len(all))
	}
	return all
}

// says is a model that says what it is told to, and notes what it is asked.
type says struct {
	likely map[string]float64
	err    error
	takes  time.Duration
	away   bool
	state  Facts
	q      Question
	asked  int
}

func (m *says) There() bool { return !m.away }

func (m *says) Ask(ctx context.Context, state Facts, q Question) (map[string]float64, error) {
	m.state, m.q = state, q
	m.asked++
	select {
	case <-time.After(m.takes):
		return m.likely, m.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func team() []string { return []string{"Coder", "Research"} }

// How well it is told, as it was measured. A change that makes it worse is seen here: fewer places
// that open by themselves, or more that open wrongly, which is what they would mind.
func TestWhereItBegins(t *testing.T) {
	t.Parallel()
	var right, opened, wrong int
	for _, w := range wishes(t) {
		m := &says{likely: w.Likely}
		at := Places{Model: m, Agents: team}.Of(t.Context(), w.Said)
		if (m.asked > 0) != (w.Likely != nil) {
			t.Errorf("%q: the model is asked %d times, and it is written down that it said %v: ask it anew", w.Said, m.asked, w.Likely)
		}
		if at == w.Place {
			right++
		}
		if at != Nowhere {
			if opened++; at != w.Place {
				wrong++
				t.Logf("%q opens %s", w.Said, at)
			}
		}
	}
	t.Logf("%d of 150 right, %d of 87 opened, %d of these wrongly", right, opened, wrong)
	if right < 116 || opened < 55 || wrong > 1 {
		t.Errorf("%d of 150 are right, %d are opened, and %d of these wrongly; it was 116, 55 and 1", right, opened, wrong)
	}
}

// Sure is what counts, and that somebody can tell. Else an agent does all of it, as ever.
func TestNothingOpensWhereNobodyIsSure(t *testing.T) {
	t.Parallel()
	open := func(how float64) map[string]float64 {
		return map[string]float64{"open": how, "later": 0, "other": 1 - how}
	}
	mail := func(how float64) map[string]float64 { return map[string]float64{"mail": how, "nowhere": 1 - how} }
	for name, c := range map[string]struct {
		said  string
		m     *says
		want  Place
		asked int
	}{
		"a word names it":            {"Check my mail", &says{likely: open(.7)}, Mail, 1},
		"and the model is not sure":  {"Check my mail", &says{likely: open(.59)}, Nowhere, 1},
		"no word names it":           {"Did Priya write to me today?", &says{likely: mail(.7)}, Mail, 1},
		"and nobody is sure":         {"Did Priya write to me today?", &says{likely: mail(.59)}, Nowhere, 1},
		"nowhere is sure":            {"Tell me a joke", &says{likely: map[string]float64{"nowhere": .9}}, Nowhere, 1},
		"it is for later":            {"Remind me to check my mail", &says{likely: open(1)}, Nowhere, 0},
		"it is for another agent":    {"Please tell Coder, the mail server is down", &says{likely: open(1)}, Nowhere, 0},
		"it is to ask one":           {"Ask research", &says{likely: mail(1)}, Nowhere, 0},
		"somebody of a like name":    {"Tell Coderre by mail that I am late", &says{likely: open(1)}, Mail, 1},
		"it is about one":            {"Did Coder send me a mail?", &says{likely: open(1)}, Mail, 1},
		"it is done here":            {"go to sleep", &says{likely: mail(1)}, Nowhere, 0},
		"it is about what they see":  {"Fill in this form with my address", &says{likely: mail(1)}, Nowhere, 0},
		"nothing was said":           {" …", &says{likely: mail(1)}, Nowhere, 0},
		"the model is not there yet": {"Check my mail", &says{likely: open(1), away: true}, Nowhere, 0},
		"the model fails":            {"Check my mail", &says{likely: open(1), err: errors.New("away")}, Nowhere, 1},
		"it fails at the other":      {"Did Priya write to me today?", &says{likely: mail(1), err: errors.New("away")}, Nowhere, 1},
		"the model is slow":          {"Check my mail", &says{likely: open(1), takes: time.Minute}, Nowhere, 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			began := time.Now()
			if got := (Places{Model: c.m, Agents: team}).Of(t.Context(), c.said); got != c.want || c.m.asked != c.asked {
				t.Errorf("%s: %q begins at %q, and the model is asked %d times; want %q and %d", name, c.said, got, c.m.asked, c.want, c.asked)
			}
			if took := time.Since(began); took > time.Second {
				t.Errorf("%s: it took %s", name, took)
			}
		})
	}
	if got := (Places{}).Of(t.Context(), "Check my mail"); got != Nowhere {
		t.Errorf("with no model it begins at %q", got)
	}
}

// The model is told whom they have, and what each answer stands for: asked with the names alone it
// was right about half as often.
func TestWhatTheModelIsToldOfAPlace(t *testing.T) {
	t.Parallel()
	m := &says{likely: map[string]float64{"web": .9}}
	if got := (Places{Model: m, Agents: team}).Of(t.Context(), "Find a plumber near me"); got != Web {
		t.Errorf("it begins at %q", got)
	}
	if at := slices.IndexFunc(m.state, func(f Fact) bool { return f.Name == "agents of the team" }); at < 0 || m.state[at].Is != "Coder, Research" || m.state[len(m.state)-1].Is != "Find a plumber near me" {
		t.Errorf("it is told %v", m.state)
	}
	if len(m.q.Answers) != len(places)+2 {
		t.Errorf("it may answer %v", m.q.Answers)
	}
	for _, a := range m.q.Answers {
		if means, is := a.Is.(string); !is || !strings.Contains(means, "For example: ") {
			t.Errorf("%s has no example: %v", a.Name, a.Is)
		}
	}
}
