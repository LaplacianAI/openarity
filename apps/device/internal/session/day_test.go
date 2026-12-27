package session

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// day is one at a computer, made up at random: agents at work, one after the other and
// at once, and a person who speaks, stops, decides and takes their leave back, on a
// network that is slow and loses things. Every press has a button of its own.
type day struct {
	r     *rand.Rand
	b     *brain
	s     *Session
	began time.Time

	mu      sync.Mutex
	steps   int
	presses []press
	leaves  []leave
	stops   []time.Time
	decided map[string]time.Time // when they answered each request
	ways    []string             // what they said that is known to go some way
	said    map[string]time.Time // when they said what
	log     []string
}

type press struct {
	button string
	at     time.Time
}

type leave struct {
	may bool
	at  time.Time
}

func (d *day) note(format string, a ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.log = append(d.log, fmt.Sprintf("%7.3f ", time.Since(d.began).Seconds())+fmt.Sprintf(format, a...))
}

func (d *day) some(most time.Duration) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	return time.Duration(d.r.Int64N(int64(most)))
}

func (d *day) one(of int) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.r.IntN(of)
}

// board shows the buttons that agents want pressed, and were not.
func (d *day) board() *pretend.Program {
	return &pretend.Program{App: act.App{Name: "Board"}, Takes: 80 * time.Millisecond, Draw: func() []screen.Item {
		d.mu.Lock()
		defer d.mu.Unlock()
		out := []screen.Item{{Kind: screen.Window, Name: "Board", Parent: -1, Enabled: true, W: 900, H: 600}}
		var names []string
		for i := range d.steps {
			names = append(names, fmt.Sprint("b", i+1))
		}
		for i := range d.ways {
			names = append(names, fmt.Sprint("a", i), fmt.Sprint("a", i, " then"))
		}
		for i, name := range names {
			if !slices.ContainsFunc(d.presses, func(p press) bool { return p.button == name && time.Since(p.at) >= 80*time.Millisecond }) {
				out = append(out, screen.Item{Kind: screen.Button, Name: name, Enabled: true, X: 10, Y: float64(30 * (i + 1)), W: 200, H: 20})
			}
		}
		return out
	}}
}

// way is that all they say went some way before: two presses.
type way struct {
	*minds
	d *day
}

func (w way) Way(_, said string) []act.Went {
	w.d.mu.Lock()
	defer w.d.mu.Unlock()
	w.d.ways = append(w.d.ways, said)
	first := fmt.Sprint("a", len(w.d.ways)-1)
	return []act.Went{{Do: steps.Press, Kind: screen.Button, Names: []string{first}}, {Do: steps.Press, Kind: screen.Button, Names: []string{first + " then"}}}
}

// pressing is a computer that notes each press as it is made.
type pressing struct {
	*pretend.Computer
	d *day
}

func (p pressing) Press(ctx context.Context, app act.App, it screen.Item) error {
	p.d.mu.Lock()
	p.d.presses = append(p.d.presses, press{it.Name, time.Now()})
	p.d.mu.Unlock()
	p.d.note("pressed %s", it.Name)
	return p.Computer.Press(ctx, app, it)
}

// works is an agent: some answers, each with what it has read by then, some steps, and
// a look at what came of them, or none.
func (d *day) works(r *run) {
	told := strings.HasPrefix(r.text, notDone)
	for range 1 + d.one(4) {
		time.Sleep(200*time.Millisecond + d.some(1500*time.Millisecond))
		if d.one(6) == 0 && !told { // it asks for leave, and goes on once that is given
			r.puts(stream.ApprovalRequested{ApprovalID: r.id})
			r.awaits()
		}
		for _, text := range r.reads() {
			d.note("%s read %q", r.id, text)
		}
		for range d.one(4) {
			if told { // it has nothing to do any more
				break
			}
			d.mu.Lock()
			d.steps++
			button := fmt.Sprint("b", d.steps)
			d.mu.Unlock()
			d.note("%s writes %s", r.id, button)
			r.does(fmt.Sprintf("press %q", button))
			time.Sleep(d.some(200 * time.Millisecond))
		}
		if d.one(2) == 0 {
			a, err := r.sees()
			d.note("%s is told %v %q %v", r.id, a.Done, a.Problem, err)
		}
	}
}

// to is who has something said, by the first word of it.
func (d *day) to(w agents.Words) []agents.Taken {
	fresh := func(agent string) agents.Taken {
		id := fmt.Sprint("run", len(d.b.runs)+1)
		d.b.names[id] = max(agent, id)
		return agents.Taken{Agent: d.b.names[id], RunID: id}
	}
	var working []string
	for id, r := range d.b.runs {
		if r.state == "" {
			working = append(working, id)
		}
	}
	slices.Sort(working)
	if agent, ok := strings.CutPrefix(w.With+w.BotID, "bot of "); ok { // to the one that asked, or a notice
		for _, id := range working {
			if d.b.names[id] == agent {
				return []agents.Taken{{Agent: agent, RunID: id, Steered: true}}
			}
		}
		return []agents.Taken{fresh(agent)}
	}
	switch how, _, _ := strings.Cut(w.Text, " "); {
	case how == "nobody":
		return []agents.Taken{{Agent: "nobody", Unanswered: "the team has no model set"}}
	case how == "again":
		return []agents.Taken{{Agent: "somebody"}}
	case len(working) > 0 && how != "new":
		id := working[d.one(len(working))]
		out := []agents.Taken{{Agent: d.b.names[id], RunID: id, Steered: true}}
		if how == "both" {
			out = append(out, fresh(""))
		}
		return out
	}
	return []agents.Taken{fresh("")}
}

// lives is what the person does, one thing after the other.
func (d *day) lives(ctx context.Context) {
	var all sync.WaitGroup
	defer all.Wait()
	for i := range 12 {
		time.Sleep(d.some(4 * time.Second))
		switch what := d.one(14); {
		case what == 0:
			d.note("they stop everything")
			d.mu.Lock()
			d.stops = append(d.stops, time.Now())
			d.mu.Unlock()
			_ = d.s.Stop(ctx)
		case what == 1:
			for _, may := range []bool{false, true} {
				d.note("leave: %v", may)
				d.mu.Lock()
				d.leaves = append(d.leaves, leave{may, time.Now()})
				d.mu.Unlock()
				d.s.Allow(may)
				time.Sleep(d.some(time.Second))
			}
		case what < 5:
			d.b.mu.Lock()
			var waits []string
			for id, r := range d.b.runs {
				if r.waits && r.state == "" {
					waits = append(waits, id)
				}
			}
			d.b.mu.Unlock()
			if slices.Sort(waits); len(waits) > 0 {
				request := waits[d.one(len(waits))]
				d.note("they answer %s", request)
				d.mu.Lock()
				d.decided[request] = time.Now()
				d.mu.Unlock()
				all.Go(func() { _ = d.s.Decide(ctx, request, d.one(4) > 0, "") })
			}
		default:
			text := fmt.Sprint([]string{"new", "to", "to", "to", "both", "nobody", "again"}[d.one(7)], " w", i)
			d.b.mu.Lock()
			d.b.late[text], d.b.slow[text] = d.some(1500*time.Millisecond), d.some(1500*time.Millisecond)
			if d.one(5) == 0 {
				d.b.lost[text] = errors.New("the line is dead")
			}
			d.b.mu.Unlock()
			d.note("they say %q", text)
			d.mu.Lock()
			d.said[text] = time.Now()
			d.mu.Unlock()
			all.Go(func() { _ = d.s.tells(ctx, text, false) })
		}
	}
}

// heard is something said, as the brain had it, and when this computer knew that.
type heard struct {
	words  agents.Words
	id     string // its message's
	to     []agents.Taken
	at     time.Time // when it was said
	out    time.Time // when it went out, after what was done ahead of it
	known  time.Time // when it was known here what became of it
	failed bool
}

// check looks at every press, whether it may have been made as things stood, and at
// every step that was not done: whether its agent was told, or else the person.
func (d *day) check(untold []string) (wrong []string) {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	for _, w := range d.b.heards {
		if w.out = w.at; !d.said[w.words.Text].IsZero() {
			w.at = d.said[w.words.Text]
		}
	}
	type step struct {
		run string
		seq int64
		at  time.Time
	}
	type look struct {
		run      string
		seq      int64
		answered time.Time
	}
	wrote, reads, started, asked, decided := map[string]step{}, map[string]int64{}, map[string]time.Time{}, map[string]time.Time{}, map[string]time.Time{}
	var looks []look
	for _, e := range d.b.chat {
		switch is := e.Event.(type) {
		case stream.RunStarted:
			started[e.RunID] = e.At
		case stream.MessageConsumed:
			for _, m := range is.MessageIDs {
				reads[e.RunID+" "+m] = e.Seq
			}
		case stream.ApprovalDecided:
			decided[e.RunID] = e.At
		case stream.Custom:
			a, ok := agents.AskedIn(agents.Event{Envelope: e})
			if !ok {
				continue
			}
			if asked[e.RunID].IsZero() {
				asked[e.RunID] = e.At
			}
			if button, ok := strings.CutPrefix(a.Do, `press "`); ok {
				wrote[strings.TrimSuffix(button, `"`)] = step{e.RunID, e.Seq, e.At}
			}
			if w := d.b.looks[a.Look]; w != nil && w.answer != nil {
				looks = append(looks, look{e.RunID, e.Seq, w.answered})
			}
		}
	}
	for _, w := range d.b.heards { // what they said in place of a yes tells of that as well
		if !strings.HasSuffix(w.words.Text, noYes) {
			continue
		}
		for _, t := range w.to {
			if seq := reads[t.RunID+" "+w.id]; seq > 0 {
				looks = append(looks, look{t.RunID, seq, d.b.chat[seq-1].At})
			}
		}
	}
	pressed := map[string]time.Time{}
	bad := func(p press, format string, a ...any) {
		wrong = append(wrong, fmt.Sprintf("%s at %.3f: ", p.button, p.at.Sub(d.began).Seconds())+fmt.Sprintf(format, a...))
	}
	last := int64(0)
	for _, p := range d.presses {
		if i, ahead := 0, strings.HasPrefix(p.button, "a"); ahead {
			_, _ = fmt.Sscanf(p.button, "a%d", &i)
			d.checkAhead(p, d.ways[i], bad)
			continue
		}
		x := wrote[p.button]
		if !pressed[p.button].IsZero() {
			bad(p, "it was pressed before")
		}
		if pressed[p.button] = p.at; x.seq < last {
			bad(p, "what comes after it in the chat was done before")
		}
		last = x.seq
		may := true
		for _, l := range d.leaves {
			if l.at.Before(p.at) {
				may = l.may
			}
		}
		if !may {
			bad(p, "there was no leave")
		}
		for _, w := range d.b.heards {
			if w.words.Notice || !w.at.Before(p.at) {
				continue
			}
			mine := slices.ContainsFunc(w.to, func(t agents.Taken) bool { return t.RunID == x.run && t.Steered })
			// Whoever did nothing here yet by then is not known here. A step is heard a moment
			// after it was written.
			known := asked[x.run].Add(100*time.Millisecond).Before(w.known) && !asked[x.run].IsZero()
			for _, began := range d.b.heards { // what they said after that stands for itself
				known = known && !(began.at.After(w.at) && slices.ContainsFunc(began.to, func(t agents.Taken) bool { return t.RunID == x.run && !t.Steered }))
			}
			switch {
			case w.known.IsZero() || p.at.Before(w.known):
				bad(p, "%q was on its way", w.words.Text)
			case w.known.Equal(p.at):
			case mine && (reads[x.run+" "+w.id] == 0 || reads[x.run+" "+w.id] > x.seq):
				bad(p, "%s had not read %q as it wrote that", x.run, w.words.Text)
			case w.failed && known && !slices.ContainsFunc(looks, func(l look) bool {
				return l.run == x.run && !l.answered.Before(w.known) && !l.answered.After(x.at)
			}):
				bad(p, "%s was not told that %q got lost", x.run, w.words.Text)
			}
		}
		for y, other := range wrote { // one before it that was not done, and nobody told its agent
			if other.run != x.run || other.seq > x.seq || !pressed[y].IsZero() {
				continue
			}
			if !slices.ContainsFunc(looks, func(l look) bool {
				return l.run == x.run && l.seq > other.seq && !l.answered.After(x.at)
			}) {
				bad(p, "%s was not done, and %s did not know", y, x.run)
			}
		}
		var stop time.Time
		for _, at := range d.stops {
			if at.Before(p.at) {
				stop = at
			}
		}
		if stop.IsZero() {
			continue
		}
		anew := decided[x.run].After(stop) && !d.decided[x.run].Before(stop)
		for _, w := range d.b.heards {
			if w.words.Notice || w.failed || !w.at.After(stop) || w.known.IsZero() || w.known.After(p.at) {
				continue
			}
			for _, t := range w.to {
				anew = anew || t.RunID == x.run || t.RunID == "" && t.Unanswered == "" || t.RunID != "" && !started[x.run].Before(w.known)
			}
		}
		if !anew {
			bad(p, "they stopped everything at %.3f, and nothing new is with %s", stop.Sub(d.began).Seconds(), x.run)
		}
	}
	for run, began := range started {
		var last step
		for button, x := range wrote {
			if x.run == run && pressed[button].IsZero() && x.seq > last.seq {
				last = x
			}
		}
		name := d.b.names[run]
		stopped := slices.ContainsFunc(d.stops, func(at time.Time) bool { // by themselves, or words on their way to it
			return !at.Before(began) || slices.ContainsFunc(d.b.heards, func(w *heard) bool {
				return !at.Before(w.at) && !at.After(w.known) && slices.ContainsFunc(w.to, func(t agents.Taken) bool { return t.RunID == run })
			})
		})
		switch {
		case last.seq == 0, stopped, d.b.runs[run].state != stream.StatusSucceeded:
		case slices.ContainsFunc(looks, func(l look) bool { return l.run == run && l.seq > last.seq }):
		case slices.ContainsFunc(untold, func(s string) bool { return strings.HasPrefix(s, name+": ") }):
		case slices.ContainsFunc(d.b.heards, func(w *heard) bool {
			if w.words.BotID == "bot of "+name {
				return w.at.After(last.at) && !w.failed && slices.ContainsFunc(w.to, func(t agents.Taken) bool { return t.RunID != "" })
			}
			for next, as := range d.b.names { // or it reads, in this run or its next, that nothing after that was done
				if as == name && strings.HasSuffix(w.words.Text, noYes) && reads[next+" "+w.id] > last.seq {
					return true
				}
			}
			return false
		}):
		default:
			wrong = append(wrong, fmt.Sprintf("%s is over since long, and nobody was told that not all of its steps were done", run))
		}
	}
	return wrong
}

// checkAhead looks at a press of a way that is known: whether it was made for the words
// that go so, before anybody had them, with leave, and with nothing else going on.
func (d *day) checkAhead(p press, said string, bad func(p press, format string, a ...any)) {
	var its *heard
	for _, w := range d.b.heards {
		if w.words.Text == said {
			its = w
		}
	}
	if its != nil && p.at.After(its.out) {
		bad(p, "%q was on its way by then", said)
	}
	may, spoke := true, d.said[said]
	for _, l := range d.leaves {
		if l.at.Before(p.at) {
			may = l.may
		}
	}
	if !may {
		bad(p, "there was no leave")
	}
	for _, at := range d.stops {
		if at.After(spoke) && at.Before(p.at) {
			bad(p, "they stopped it before that")
		}
	}
	for text, at := range d.said {
		if at.After(spoke) && at.Before(p.at) {
			bad(p, "they said %q before that", text)
		}
	}
	for _, w := range d.b.heards {
		if w.at.Before(spoke) && w.known.After(spoke) {
			bad(p, "%q was on its way", w.words.Text)
		}
	}
}

// Whatever happens, and in whatever order it is heard, nothing is pressed that may not
// be: with no leave, twice, out of its order, while they speak, before its agent has
// read what they said, after a step that was not done, or after a stop.
func TestARandomDay(t *testing.T) {
	t.Parallel()
	const days = 100
	pressed := 0
	for seed := range uint64(days) {
		synctest.Test(t, func(t *testing.T) {
			d := &day{r: rand.New(rand.NewPCG(seed, 7)), began: time.Now(), decided: map[string]time.Time{}, said: map[string]time.Time{}}
			d.b = newBrain(d.works)
			d.b.names, d.b.follows = map[string]string{}, true
			d.b.to, d.b.deaf = d.to, seed%2 == 0
			var judge act.Judge
			if seed%3 > 0 {
				judge = calm{}
			}
			sam := &person{}
			for range 40 {
				a := act.Answer{Yes: d.one(5) > 0}
				if d.one(6) == 0 {
					a = act.Answer{Said: "not that one"}
				}
				sam.answers = append(sam.answers, after(d.some(3*time.Second), a))
			}
			d.s = New(d.b, mac, pressing{pretend.New(d.board()), d}, sam, judge, way{&minds{}, d})
			d.s.Allow(true)
			ctx, quit := context.WithCancel(t.Context())
			listens := later(0, func() { _ = d.s.Listen(ctx) })
			d.lives(ctx)
			time.Sleep(10 * time.Minute)
			quit()
			listens()
			for _, r := range d.b.runs {
				r.stop()
			}
			time.Sleep(time.Minute)
			if wrong := d.check(sam.untold); len(wrong) > 0 {
				t.Errorf("day %d:\n  %s\n\n%s", seed, strings.Join(wrong, "\n  "), strings.Join(d.log, "\n"))
			}
			pressed += len(d.presses)
		})
		if t.Failed() {
			return
		}
	}
	if t.Logf("%d presses in %d days", pressed, days); pressed < days {
		t.Errorf("only %d presses in %d days: too few to say anything", pressed, days)
	}
}
