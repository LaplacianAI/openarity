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

// rows are the lines of a file of testdata.
func rows[T any](t *testing.T, file string) (all []T) {
	t.Helper()
	f, err := os.Open("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	for lines := bufio.NewScanner(f); lines.Scan(); {
		var one T
		if err := json.Unmarshal(lines.Bytes(), &one); err != nil {
			t.Fatal(err)
		}
		all = append(all, one)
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

var team = []string{"Coder", "Research"}

// How well it is told, as it was measured: ten places with three things they said at each, 81 other
// sentences, and what qev-0.8b said to each. A change that makes it worse is seen here: fewer places
// that open by themselves, or more that open wrongly, which is what they would mind.
func TestWhereItBegins(t *testing.T) {
	t.Parallel()
	var were []Place
	var names []string
	for _, w := range rows[struct {
		Name, Is string
		Heard    []string
	}](t, "were.jsonl") {
		were, names = append(were, Place{w.Is, w.Heard}), append(names, w.Name)
	}
	var right, wrong, places, all int
	for _, w := range rows[struct {
		Said, At string
		Likely   map[string]float64
	}](t, "places.jsonl") {
		m := &says{likely: w.Likely}
		at, is := Places{m}.Of(t.Context(), w.Said, were, team)
		for _, a := range m.q.Answers {
			if _, told := w.Likely[a.Name]; !told {
				t.Errorf("%q: it is not written down what the model says of %q: ask it anew (TestTheModelItself)", w.Said, a.Name)
			}
		}
		if (m.asked > 0) != (w.Likely != nil) {
			t.Errorf("%q: the model is asked %d times, and it is written down that it said %v", w.Said, m.asked, w.Likely)
		}
		if all++; w.At != "" {
			places++
		}
		switch {
		case is && names[at] == w.At:
			right++
		case is:
			wrong++
			t.Logf("%q opens %s", w.Said, names[at])
		}
	}
	if all != 81 || places != 46 || right < 32 || wrong > 2 {
		t.Errorf("%d of %d places are opened, and %d wrongly, for %d sentences; it was 32 of 46, 2 and 81", right, places, wrong, all)
	}
}

// Sure is what counts, and that somebody can tell. Else an agent does all of it, as ever.
func TestNothingOpensWhereNobodyIsSure(t *testing.T) {
	t.Parallel()
	were := []Place{{"Blorp", []string{"show me the zibbles"}}, {"Quux, in Chrome", []string{"can you open my board"}}}
	board := func(how float64) map[string]float64 { return map[string]float64{"board": how, elsewhereYet: 1 - how} }
	const none = -1
	for name, c := range map[string]struct {
		said  string
		m     *says
		want  int
		asked int
	}{
		"it is sure":                 {"what is new on the board", &says{likely: board(.7)}, 1, 1},
		"the other one":              {"any zibbles", &says{likely: map[string]float64{"zibbl": .8}}, 0, 1},
		"it is not sure":             {"what is new on the board", &says{likely: board(.49)}, none, 1},
		"nowhere is sure":            {"Tell me a joke", &says{likely: board(.1)}, none, 1},
		"it is for later":            {"Remind me to check the board", &says{likely: board(1)}, none, 0},
		"it is for another agent":    {"Please tell Coder, the board is down", &says{likely: board(1)}, none, 0},
		"it is to ask one":           {"Ask research", &says{likely: board(1)}, none, 0},
		"somebody of a like name":    {"Tell Coderre on the board that I am late", &says{likely: board(1)}, 1, 1},
		"it is about one":            {"Did Coder write on the board?", &says{likely: board(1)}, 1, 1},
		"it is done here":            {"go to sleep", &says{likely: board(1)}, none, 0},
		"nothing was said":           {" …", &says{likely: board(1)}, none, 0},
		"the model is not there yet": {"open my board", &says{likely: board(1), away: true}, none, 0},
		"the model fails":            {"open my board", &says{likely: board(1), err: errors.New("away")}, none, 1},
		"the model is slow":          {"open my board", &says{likely: board(1), takes: time.Minute}, none, 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			began := time.Now()
			got, is := Places{c.m}.Of(t.Context(), c.said, were, team)
			if !is {
				got = none
			}
			if got != c.want || c.m.asked != c.asked {
				t.Errorf("%s: %q begins at %d, and the model is asked %d times; want %d and %d", name, c.said, got, c.m.asked, c.want, c.asked)
			}
			if took := time.Since(began); took > time.Second {
				t.Errorf("%s: it took %s", name, took)
			}
		})
	}
	if _, is := (Places{}).Of(t.Context(), "open my board", were, team); is {
		t.Error("with no model it begins somewhere")
	}
	if m := (&says{likely: board(1)}); true {
		if _, is := (Places{m}).Of(t.Context(), "open my board", nil, team); is || m.asked != 0 {
			t.Error("nobody was anywhere, and it begins somewhere")
		}
	}
}

// The model is told of a few places alone, each by what they call it: those that fit the words come
// first, and then those they were at last.
func TestWhichPlacesTheModelIsAskedAbout(t *testing.T) {
	t.Parallel()
	var were []Place
	for _, called := range []string{"zibbles", "bloops", "quuxes", "frobs", "gronks", "flimps", "elsewhere"} {
		were = append(were, Place{strings.ToUpper(called), []string{"open my " + called}})
	}
	were = append(were, Place{"Blorp", []string{"open my bloops"}}, Place{"Snork", []string{"hm"}})
	ask := func(said string) (names []string, q Question) {
		m := &says{}
		_, _ = Places{m}.Of(t.Context(), said, were, nil)
		for _, a := range m.q.Answers {
			names = append(names, a.Name)
		}
		return names, m.q
	}
	names, q := ask("are there new flimps")
	if want := []string{"flimps", "zibbles", "bloops", "quuxes", "frobs", elsewhereYet}; !slices.Equal(names, want) {
		t.Errorf("it is asked about %q, want %q", names, want)
	}
	if got := q.Answers[0].Is; got != "where they were as they said “open my flimps”: FLIMPS" {
		t.Errorf("the first is told as %v", got)
	}
	if names, _ = ask("the bloops and the elsewhere"); !slices.Equal(names[:3], []string{"bloops", "elsewhere 2", "bloops 2"}) {
		t.Errorf("two of one name, and one that is called like none, are %q", names)
	}
	were = []Place{{"One", []string{"the blue one there"}}, {"Two", []string{"open my mail"}}}
	if names, _ = ask("the blue mail"); names[0] != "mail" {
		t.Errorf("what they call it does not come first: %q", names)
	}
	if got := nameOf(Place{Is: "Snork", Said: []string{"hm"}}, nil); got == "" {
		t.Error("one has no name")
	}
}
