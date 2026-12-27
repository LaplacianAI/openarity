package session

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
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
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// day is one at a computer, made up at random: agents at work, one after the other and
// at once, who hand parts of it to others, and a person who speaks, stops, decides and
// takes their leave back, on a network that is slow and loses things. Every press has a
// button of its own.
type day struct {
	seed  uint64
	b     *brain
	s     *Session
	began time.Time

	mu      sync.Mutex
	steps   int
	presses []press
	leaves  []leave
	stops   []time.Time
	decided map[string][]time.Time // when they answered what each run asked
	halts   []press                // the agents they were told of that were held by a stop
	silent  []silence              // looks that got no answer
	log     []string
}

type press struct {
	button string
	at     time.Time
}

type silence struct {
	run         string
	at, givenUp time.Time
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

// chance is that of one who acts in a day, by themselves: so nothing they do hangs on who
// was first where two do something at once.
type chance struct{ r *rand.Rand }

func (d *day) of(who string) chance {
	h := fnv.New64a()
	_, _ = h.Write([]byte(who))
	return chance{rand.New(rand.NewPCG(d.seed, h.Sum64()))}
}

func (c chance) some(most time.Duration) time.Duration { return time.Duration(c.r.Int64N(int64(most))) }
func (c chance) one(of int) int                        { return c.r.IntN(of) }

// board shows the buttons that agents want pressed, and were not.
func (d *day) board() *pretend.Program {
	return &pretend.Program{App: act.App{Name: "Board"}, Takes: 80 * time.Millisecond, Draw: func() []screen.Item {
		d.mu.Lock()
		defer d.mu.Unlock()
		out := []screen.Item{{Kind: screen.Window, Name: "Board", Parent: -1, Enabled: true, W: 900, H: 600}}
		for i := range d.steps {
			name := fmt.Sprint("b", i+1)
			if !slices.ContainsFunc(d.presses, func(p press) bool { return p.button == name && time.Since(p.at) >= 80*time.Millisecond }) {
				out = append(out, screen.Item{Kind: screen.Button, Name: name, Enabled: true, X: 10, Y: float64(30 * (i + 1)), W: 200, H: 20})
			}
		}
		return out
	}}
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

// watched is a person who is told when an agent was held by a stop.
type watched struct {
	*person
	d *day
}

func (w watched) NotDone(agent, why string) {
	if w.person.NotDone(agent, why); why == halted {
		w.d.mu.Lock()
		defer w.d.mu.Unlock()
		w.d.halts = append(w.d.halts, press{agent, time.Now()})
	}
}

// hands has another agent go on with something: with a part of what a run does, or by
// itself. It gives a wait until that is over. There are only so many agents in a day.
func (d *day) hands(r *run, part bool) (wait func()) {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	if len(d.b.runs) >= 20 {
		return func() {}
	}
	id := fmt.Sprint("run", len(d.b.runs)+1)
	d.b.names[id] = id
	d.b.begins(r.ctx, id, message{"for " + id, "go on with this"}, map[bool]string{true: r.id}[part])
	d.note("%s hands %s something, a part: %v", r.id, id, part)
	return func() { r.finishes(id) }
}

// works is an agent: some answers, each with what it has read by then, some steps, and
// a look at what came of them, or none. It may hand something on, and is over once all
// parts of its work are. One that does a part has no computer, but may ask them for leave.
func (d *day) works(r *run) {
	me, told := d.of(r.id), strings.HasPrefix(r.text, notDone)
	d.b.mu.Lock()
	helps := d.b.of[r.id] != ""
	d.b.mu.Unlock()
	var parts []func()
	defer func() {
		for _, wait := range parts {
			wait()
		}
	}()
	for range 1 + me.one(4) {
		time.Sleep(200*time.Millisecond + me.some(1500*time.Millisecond))
		if me.one(6) == 0 && !told && r.ctx.Err() == nil {
			part := me.one(4) > 0
			wait := d.hands(r, part)
			if part {
				parts = append(parts, wait)
			}
			if part && me.one(2) == 0 {
				wait()
			}
		}
		if me.one(6) == 0 && !told { // it asks for leave, and goes on once that is given
			r.puts(stream.ApprovalRequested{ApprovalID: r.id})
			r.awaits()
		}
		for _, text := range r.reads() {
			d.note("%s read %q", r.id, text)
		}
		for range me.one(4) {
			if told || helps { // it has nothing to do here
				break
			}
			d.mu.Lock()
			d.steps++
			button := fmt.Sprint("b", d.steps)
			d.mu.Unlock()
			d.note("%s writes %s", r.id, button)
			r.does(fmt.Sprintf("press %q", button))
			time.Sleep(me.some(200 * time.Millisecond))
		}
		if me.one(2) == 0 && !helps {
			looked := time.Now()
			a, err := r.sees()
			if errors.Is(err, errSilent) {
				d.mu.Lock()
				d.silent = append(d.silent, silence{r.id, looked, time.Now()})
				d.mu.Unlock()
			}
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
		if r.state == "" && d.b.of[id] == "" { // nobody speaks to a part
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
		id := working[d.of(w.Text).one(len(working))]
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
	they := d.of("they")
	for i := range 12 {
		time.Sleep(they.some(4 * time.Second))
		switch what := they.one(14); {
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
				time.Sleep(they.some(time.Second))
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
				request, yes := waits[they.one(len(waits))], they.one(4) > 0
				d.note("they answer %s", request)
				d.mu.Lock()
				d.decided[request] = append(d.decided[request], time.Now())
				d.mu.Unlock()
				all.Go(func() { _ = d.s.Decide(ctx, request, yes, "") })
			}
		default:
			text := fmt.Sprint([]string{"new", "to", "to", "to", "both", "nobody", "again"}[they.one(7)], " w", i)
			d.b.mu.Lock()
			d.b.late[text], d.b.slow[text] = they.some(1500*time.Millisecond), they.some(1500*time.Millisecond)
			if they.one(5) == 0 {
				d.b.lost[text] = errors.New("the line is dead")
			}
			d.b.mu.Unlock()
			d.note("they say %q", text)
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
	known  time.Time // when it was known here what became of it
	failed bool
}

// whole is the run that another is a part of in the end, or that itself. The brain's lock
// is held.
func (d *day) whole(run string) string {
	for d.b.of[run] != "" {
		run = d.b.of[run]
	}
	return run
}

// check looks at every press, whether it may have been made as things stood, and at
// every step that was not done: whether its agent was told, or else the person.
func (d *day) check(untold []string) (wrong []string) {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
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
	steps, reads, decided := map[string]step{}, map[string]int64{}, map[string][]time.Time{}
	started, asked, over := map[string]time.Time{}, map[string]time.Time{}, map[string]time.Time{}
	var looks []look
	for _, e := range d.b.chat {
		switch is := e.Event.(type) {
		case stream.RunStarted:
			started[e.RunID] = e.At
		case stream.MessageConsumed:
			for _, m := range is.MessageIDs {
				reads[e.RunID+" "+m] = e.Seq
			}
		case stream.RunFinished:
			over[e.RunID] = e.At
		case stream.ApprovalDecided:
			decided[e.RunID] = append(decided[e.RunID], e.At)
		case stream.Custom:
			a, ok := agents.AskedIn(agents.Event{Envelope: e})
			if !ok {
				continue
			}
			if asked[e.RunID].IsZero() {
				asked[e.RunID] = e.At
			}
			if button, ok := strings.CutPrefix(a.Do, `press "`); ok {
				steps[strings.TrimSuffix(button, `"`)] = step{e.RunID, e.Seq, e.At}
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
	// goes is whether a run goes by something from after a moment, by another: what they said
	// or decided since is with it, or it began after that was with someone. It counts as well
	// that it was told of what was, where told says so. That a run began is heard a moment
	// later: with slack as much, it may go by something, and with as much less it is sure to.
	const heardIn = 100 * time.Millisecond
	var goes func(run string, since, by time.Time, slack time.Duration, told bool) bool
	goes = func(run string, since, by time.Time, slack time.Duration, told bool) bool {
		for _, w := range d.b.heards {
			if w.failed || !w.at.After(since) || w.known.IsZero() || w.known.After(by) {
				continue
			}
			if w.words.Notice { // which goes by what the run went by that it is of
				if slices.ContainsFunc(w.to, func(t agents.Taken) bool { return t.RunID == run }) {
					for of, name := range d.b.names {
						if of != run && "bot of "+name == w.words.BotID && started[of].Before(w.at) && goes(of, since, w.at, slack, told) {
							return true
						}
					}
				}
				continue
			}
			for _, t := range w.to {
				switch {
				case t.RunID == run, t.RunID == "" && t.Unanswered == "" && !told:
					return true
				case t.RunID == "" && t.Unanswered != "":
				case !started[run].Add(slack).Before(w.known):
					return true
				}
			}
		}
		for request, all := range d.decided { // each of which was in the chat at once
			if d.whole(request) == run && slices.ContainsFunc(all, func(at time.Time) bool {
				return !at.Before(since) && !at.After(by) && slices.ContainsFunc(decided[request], at.Equal)
			}) {
				return true
			}
		}
		return told && slices.ContainsFunc(looks, func(l look) bool { return l.run == run && !l.answered.Before(since) && !l.answered.After(by) })
	}
	pressed := map[string]time.Time{}
	bad := func(p press, format string, a ...any) {
		wrong = append(wrong, fmt.Sprintf("%s at %.3f: ", p.button, p.at.Sub(d.began).Seconds())+fmt.Sprintf(format, a...))
	}
	stopBy := func(by time.Time) (stop time.Time) { // the last one
		for _, at := range d.stops {
			if at.Before(by) {
				stop = at
			}
		}
		return stop
	}
	last := int64(0)
	for _, p := range d.presses {
		x := steps[p.button]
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
			for _, at := range d.stops { // from there on it is begun anew
				known = known && (!at.After(started[x.run]) || !at.Before(w.known))
			}
			for _, began := range d.b.heards { // what they said after that stands for itself
				known = known && !(began.at.After(w.at) && slices.ContainsFunc(began.to, func(t agents.Taken) bool { return t.RunID == x.run && !t.Steered }))
			}
			switch {
			case w.known.IsZero() || p.at.Before(w.known):
				bad(p, "%q was on its way", w.words.Text)
			case w.known.Equal(p.at):
			case mine && (reads[x.run+" "+w.id] == 0 || reads[x.run+" "+w.id] > x.seq):
				bad(p, "%s had not read %q as it wrote that", x.run, w.words.Text)
			case !w.failed, slices.ContainsFunc(d.stops, func(at time.Time) bool { return !at.Before(w.at) && !at.After(w.known) }): // or they gave it up
			case known && !slices.ContainsFunc(looks, func(l look) bool {
				return l.run == x.run && !l.answered.Before(w.known) && !l.answered.After(x.at)
			}), !goes(x.run, w.known, p.at, heardIn, true):
				bad(p, "%s was not told that %q got lost", x.run, w.words.Text)
			}
		}
		for y, other := range steps { // one before it that was not done, and nobody told its agent
			if other.run != x.run || other.seq > x.seq || !pressed[y].IsZero() {
				continue
			}
			if !slices.ContainsFunc(looks, func(l look) bool {
				return l.run == x.run && l.seq > other.seq && !l.answered.After(x.at)
			}) {
				bad(p, "%s was not done, and %s did not know", y, x.run)
			}
		}
		if stop := stopBy(p.at); !stop.IsZero() && !goes(x.run, stop, p.at, heardIn, false) {
			bad(p, "they stopped everything at %.3f, and nothing new is with %s", stop.Sub(d.began).Seconds(), x.run)
		}
	}
	for _, h := range d.halts { // of whom it is said that they are held by a stop, or were, and are over
		held := false
		for run, name := range d.b.names {
			stop := stopBy(h.at)
			held = held || name == h.button && !stop.IsZero() &&
				(!goes(run, stop, h.at.Add(-heardIn), -heardIn, false) || !over[run].IsZero() && !h.at.Before(over[run]))
		}
		if !held {
			wrong = append(wrong, fmt.Sprintf("%s was held at %.3f, and goes by something new", h.button, h.at.Sub(d.began).Seconds()))
		}
	}
	for _, l := range d.silent { // unless they stopped it, by then or while it waited
		if stop := stopBy(l.givenUp); stop.IsZero() || goes(l.run, stop, l.at.Add(-heardIn), -heardIn, false) {
			wrong = append(wrong, fmt.Sprintf("%s looked at %.3f, and got no answer", l.run, l.at.Sub(d.began).Seconds()))
		}
	}
	for run := range started {
		var last step
		for button, x := range steps {
			if x.run == run && pressed[button].IsZero() && x.seq > last.seq {
				last = x
			}
		}
		name := d.b.names[run]
		stop := stopBy(last.at.Add(heardIn)) // by themselves, or words on their way to it
		stopped := !stop.IsZero() && !goes(run, stop, last.at, -heardIn, false) || slices.ContainsFunc(d.stops, func(at time.Time) bool {
			return !at.Before(last.at) || slices.ContainsFunc(d.b.heards, func(w *heard) bool {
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

// Whatever happens, and in whatever order it is heard, nothing is pressed that may not
// be: with no leave, twice, out of its order, while they speak, before its agent has
// read what they said, after a step that was not done, or after a stop.
func TestARandomDay(t *testing.T) {
	t.Parallel()
	const days = 100
	pressed := 0
	for seed := range uint64(days) {
		synctest.Test(t, func(t *testing.T) {
			d := &day{seed: seed, began: time.Now(), decided: map[string][]time.Time{}}
			d.b = newBrain(d.works)
			d.b.names, d.b.follows = map[string]string{}, true
			d.b.to, d.b.deaf = d.to, seed%2 == 0
			var judge act.Judge
			if seed%3 > 0 {
				judge = calm{}
			}
			sam, asked := &person{}, d.of("asked")
			for range 40 {
				a := act.Answer{Yes: asked.one(5) > 0}
				if asked.one(6) == 0 {
					a = act.Answer{Said: "not that one"}
				}
				sam.answers = append(sam.answers, after(asked.some(3*time.Second), a))
			}
			d.s = New(d.b, mac, pressing{pretend.New(d.board()), d}, watched{sam, d}, judge, &minds{})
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
	if t.Logf("%d presses in %d days", pressed, days); pressed < 4*days {
		t.Errorf("only %d presses in %d days: too few to say anything", pressed, days)
	}
}
