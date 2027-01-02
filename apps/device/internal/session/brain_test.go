package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

const mac = "mac" // this computer's id

// brain is a server that a test plays. Its chat is numbered and followed as the
// real one's is, and its looks wait for the computer as long, and no longer.
type brain struct {
	// works is what an agent does, from being asked until it is done.
	works func(r *run)
	// to is who has what was said; nil is a run of its own for everything.
	to func(w agents.Words) []agents.Taken
	// trip is how long words are on their way.
	trip time.Duration

	mu    sync.Mutex
	news  chan struct{} // closed as something is written or answered
	chat  []stream.Envelope
	said  []agents.Words
	runs  map[string]*run
	of    map[string]string // the run that each does a part for, if it does
	names map[string]string // whose each is, where a test wants that told
	looks map[string]*waited
	beats []string // what the computer said to looks before it answered
	held  []string // and what of the person's held it up, with each
	no    int      // with which status it refuses a word of that, if it does
	stops []string
	// unasked is the runs that no words of theirs led to, and silent that the server does not tell which those are.
	unasked map[string]bool
	silent  bool
	deaf    bool // whether runs go on that were asked to stop
	hangs   bool // whether a stop is never answered
	// follows is whether words that a run never read are the next run's, which begins
	// with them, as they are with the real one.
	follows bool
	// deafTo is how many answers to a look are lost on their way.
	deafTo int
	// lag is how long after its words a stream brings the first of the chat, and
	// slow how long the words themselves go unanswered, which got there.
	lag, slow map[string]time.Duration
	// late is how much longer some words are on their way than others.
	late map[string]time.Duration
	// heards is all that was said, and what became of it.
	heards []*heard
	// cut is the streams that bring nothing while it holds, by the words they are
	// of: their connection is gone, and nobody was told.
	cut map[string]bool
	// lost is why words do not get through, by what they are.
	lost map[string]error
	// gone is why every stream ends, once it does.
	gone error
}

type waited struct {
	run    string
	at     time.Time // when the computer last said something
	still  agents.Still
	answer *agents.Answer
	// answered is when that came.
	answered time.Time
}

// run is an agent at work, as a test plays it.
type run struct {
	b    *brain
	id   string
	text string // what it was asked
	ctx  context.Context
	stop context.CancelFunc

	unread []message // guarded by the brain's lock, as all below
	state  stream.Status
	waits  bool   // for the person
	on     string // the run it waits for, as one that does a part for it
}

type message struct{ id, text string }

func newBrain(works func(r *run)) *brain {
	return &brain{
		works: works, news: make(chan struct{}), runs: map[string]*run{}, of: map[string]string{}, looks: map[string]*waited{},
		cut: map[string]bool{}, lost: map[string]error{}, lag: map[string]time.Duration{}, slow: map[string]time.Duration{},
		late: map[string]time.Duration{},
	}
}

// put adds an event to the chat, with the lock held.
func (b *brain) put(run string, e stream.Event) int64 {
	b.chat = append(b.chat, stream.Envelope{Seq: int64(len(b.chat) + 1), At: time.Now(), RunID: run, Event: e})
	b.tells()
	return int64(len(b.chat))
}

// tells has all who wait for something look again. The lock is held.
func (b *brain) tells() {
	close(b.news)
	b.news = make(chan struct{})
}

// reads waits for news, and then as long as the real one takes to read it. What a
// test changes by itself is seen in a quarter of a second.
func reads(news <-chan struct{}) {
	select {
	case <-news:
		time.Sleep(50 * time.Millisecond)
	case <-time.After(250 * time.Millisecond):
	}
}

func (b *brain) Say(ctx context.Context, w agents.Words, after int64) agents.Heard {
	return func(yield func(agents.Event, error) bool) {
		b.mu.Lock()
		trip, is := b.trip+b.late[w.Text], &heard{words: w, at: time.Now()}
		b.heards = append(b.heards, is)
		b.mu.Unlock()
		known := func(failed bool) {
			b.mu.Lock()
			defer b.mu.Unlock()
			is.known, is.failed = time.Now(), failed
		}
		time.Sleep(trip)
		if ctx.Err() != nil {
			known(true)
			yield(agents.Event{}, ctx.Err())
			return
		}
		b.mu.Lock()
		err := b.lost[w.Text]
		if w.Computer != nil && (len(w.Computer.Screen) > 64<<10 || strings.ContainsRune(w.Computer.Screen, 0)) {
			err = errors.New("the brain refuses that window")
		}
		if err != nil {
			b.mu.Unlock()
			known(true)
			yield(agents.Event{}, err)
			return
		}
		b.said = append(b.said, w)
		m := message{fmt.Sprintf("m%d", len(b.said)), w.Text}
		at := b.put("", stream.Message{ID: m.id, Parts: []stream.Part{{Type: stream.PartText, Text: w.Text}}})
		to := []agents.Taken{{Agent: "Max", RunID: fmt.Sprintf("run%d", len(b.runs)+1)}}
		if b.to != nil {
			to = b.to(w)
		}
		for i, t := range to {
			if t.RunID != "" {
				to[i].BotID = "bot of " + t.Agent
			}
			b.asks(ctx, t, m)
		}
		is.id, is.to = m.id, to
		slow := b.slow[w.Text]
		b.mu.Unlock()
		time.Sleep(slow)
		known(false)
		if after == stream.Start {
			after = at
		}
		value, _ := json.Marshal(agents.Reach{MessageID: m.id, To: to})
		if yield(agents.Event{Envelope: stream.Envelope{Seq: after, Event: stream.Custom{Name: agents.Delivered, Value: value}}, Own: true}, nil) {
			b.follow(ctx, w.Text, after, func() bool { return !slices.ContainsFunc(to, func(t agents.Taken) bool { return b.atWork(t.RunID) }) }, yield)
		}
	}
}

// asks begins a run with a message, or gives it to the one at work.
func (b *brain) asks(ctx context.Context, t agents.Taken, m message) {
	r := b.runs[t.RunID]
	switch {
	case t.RunID == "":
	case r != nil:
		r.unread = append(r.unread, m)
		r.waits = false
	default:
		b.begins(ctx, t.RunID, m)
	}
}

// begins is a run that begins with a message, as a part of another if one is given.
func (b *brain) begins(ctx context.Context, id string, m message, of ...string) {
	r := &run{b: b, id: id, text: m.text}
	r.ctx, r.stop = context.WithCancel(context.WithoutCancel(ctx))
	b.runs[id] = r
	b.put(id, stream.MessageConsumed{MessageIDs: []string{m.id}}) // which the real one says as it is queued
	b.put(id, stream.RunStarted{Agent: "Max", ParentRunID: strings.Join(of, "")})
	b.of[id] = strings.Join(of, "")
	go func() {
		defer r.stop()
		b.works(r)
		b.mu.Lock()
		defer b.mu.Unlock()
		if r.state = stream.StatusSucceeded; r.ctx.Err() != nil {
			r.state = stream.StatusCancelled
		}
		b.put(id, stream.RunFinished{Status: r.state})
		if b.follows && r.state == stream.StatusSucceeded && len(r.unread) > 0 {
			next := fmt.Sprint("run", len(b.runs)+1)
			b.names[next] = b.names[id]
			b.begins(ctx, next, r.unread[0])
			b.runs[next].unread = r.unread[1:]
		}
	}()
}

// atWork is whether a run goes on by itself, and not only once the person says so.
func (b *brain) atWork(id string) bool {
	r := b.runs[id]
	return r != nil && r.state == "" && !r.waits && (r.on == "" || b.atWork(r.on))
}

// follow gives the chat after an event until over says that it is.
func (b *brain) follow(ctx context.Context, words string, after int64, over func() bool, yield func(agents.Event, error) bool) {
	b.mu.Lock()
	lag := b.lag[words]
	b.mu.Unlock()
	time.Sleep(lag)
	var news chan struct{}
	for ; ; reads(news) {
		if ctx.Err() != nil {
			yield(agents.Event{}, ctx.Err())
			return
		}
		b.mu.Lock()
		done, cut, gone := over(), b.cut[words], b.gone
		chat, of, names := slices.Clone(b.chat[after:]), maps.Clone(b.of), maps.Clone(b.names)
		news = b.news
		b.mu.Unlock()
		if gone != nil {
			yield(agents.Event{}, gone)
			return
		}
		if cut {
			continue
		}
		for _, env := range chat {
			after = env.Seq
			e := agents.Event{Envelope: env, Agent: names[env.RunID], Whole: env.RunID, Late: time.Since(env.At)}
			for of[e.Whole] != "" {
				e.Whole = of[e.Whole]
			}
			if !yield(e, nil) {
				return
			}
		}
		if done {
			return
		}
	}
}

func (b *brain) Decide(ctx context.Context, approval string, after int64, yes bool, reason string) agents.Heard {
	return func(yield func(agents.Event, error) bool) {
		b.mu.Lock()
		trip, err := b.trip, b.lost[approval]
		b.mu.Unlock()
		if time.Sleep(trip); err != nil {
			yield(agents.Event{}, err)
			return
		}
		b.mu.Lock()
		if after == stream.Start { // it was asked last
			after = int64(len(b.chat))
		}
		b.put(approval, stream.ApprovalDecided{ApprovalID: approval, Decision: map[bool]string{true: "approved", false: "denied"}[yes]})
		r := b.runs[approval] // a test names it by its run
		r.waits = false
		r.unread = append(r.unread, message{"", fmt.Sprint(yes, " ", reason)})
		slow := b.slow[approval]
		b.mu.Unlock()
		time.Sleep(slow)
		if yield(agents.Event{Envelope: stream.Envelope{Seq: after, Event: stream.Custom{Name: "decided"}}, Own: true}, nil) {
			b.follow(ctx, approval, after, func() bool { return !b.atWork(approval) }, yield)
		}
	}
}

func (b *brain) Listen(ctx context.Context, after int64) agents.Heard {
	return func(yield func(agents.Event, error) bool) {
		b.mu.Lock()
		slow := b.slow[""]
		b.mu.Unlock()
		select {
		case <-time.After(slow):
		case <-ctx.Done():
			yield(agents.Event{}, ctx.Err())
			return
		}
		b.mu.Lock()
		if after == stream.Start {
			after = int64(len(b.chat))
		}
		b.mu.Unlock()
		if yield(agents.Event{Envelope: stream.Envelope{Seq: after, Event: stream.Custom{Name: "at_work"}}, Own: true}, nil) {
			b.follow(ctx, "", after, func() bool { return false }, yield)
		}
	}
}

func (b *brain) Answer(ctx context.Context, look string, a agents.Answer) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.looks[look]
	bad := func(s string, most int) bool { return len(s) > most || strings.ContainsRune(s, 0) }
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case len(a.Done) > 200, slices.ContainsFunc(a.Done, func(s string) bool { return bad(s, 2<<10) }), bad(a.Problem, 2<<10),
		a.Screen != nil && bad(*a.Screen, 64<<10), a.Still != "" && (a.Done != nil || a.Screen != nil):
		return errors.New("the brain refuses that answer")
	case w == nil || w.run != a.Run || b.runs[a.Run].state != "":
		return errors.New("no run at work on this computer waits for that look")
	case w.answer != nil:
		return nil
	case a.Still != "":
		if b.no != 0 && a.Problem != "" {
			return &agents.RefusedError{Status: b.no, Why: "still comes alone"}
		}
		b.beats, b.held = append(b.beats, string(a.Still)), append(b.held, a.Problem)
		w.still, w.at = a.Still, time.Now()
	case b.deafTo > 0:
		b.deafTo--
		return errors.New("the server cannot be reached")
	default:
		w.answer, w.answered = &a, time.Now()
		b.tells()
	}
	return nil
}

func (b *brain) StopBehind(context.Context, string, int32) error { return nil }

func (b *brain) Stop(ctx context.Context, id string) error {
	b.mu.Lock()
	hangs := b.hangs
	b.mu.Unlock()
	if hangs {
		<-ctx.Done()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if b.stops = append(b.stops, id); b.deaf {
		return nil
	}
	if r := b.runs[id]; r != nil {
		r.stop()
	}
	for run, r := range b.runs {
		for of := b.of[run]; of != ""; of = b.of[of] {
			if of == id {
				r.stop()
			}
		}
	}
	return nil
}

// stopped is the runs that were asked to stop.
func (b *brain) stopped() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.stops)
}

// writes is some of the agent's words.
func (r *run) writes(text string) { r.puts(stream.TextMessageChunk{Delta: text}) }

// does is steps for this computer, a line each.
func (r *run) does(steps ...string) {
	for _, s := range steps {
		r.doesAt(mac, s)
	}
}

func (r *run) doesAt(device, step string) { r.device(agents.Asked{DeviceID: device, Do: step}) }

func (r *run) device(a agents.Asked) {
	r.b.mu.Lock()
	part, unasked := r.b.of[r.id] != "", r.b.unasked[r.id]
	a.Unasked = &unasked
	r.b.mu.Unlock()
	if part {
		panic("the brain gives no computer to who does a part")
	}
	if r.b.silent {
		a.Unasked = nil
	}
	value, _ := json.Marshal(a)
	r.puts(stream.Custom{Name: "device", Value: value})
}

func (r *run) puts(e stream.Event) {
	r.b.mu.Lock()
	defer r.b.mu.Unlock()
	r.b.put(r.id, e)
}

var errSilent = errors.New("their computer has not answered")

// sees waits for the computer's answer to a look, as long as the brain does: half
// a minute after the last sign of it, five where the person is asked something.
func (r *run) sees() (agents.Answer, error) { return r.asks(agents.Asked{}) }

// asks is a look that may ask for more than the window.
func (r *run) asks(a agents.Asked) (agents.Answer, error) {
	r.b.mu.Lock()
	look := fmt.Sprintf("look%d", len(r.b.looks)+1)
	w := &waited{run: r.id, at: time.Now()}
	r.b.looks[look] = w
	r.b.mu.Unlock()
	a.DeviceID, a.Look = mac, look
	r.device(a)
	var news chan struct{}
	for ; ; reads(news) {
		r.b.mu.Lock()
		a, silent, most := w.answer, time.Since(w.at), 30*time.Second
		if w.still == agents.Asking {
			most = 5 * time.Minute
		}
		news = r.b.news
		r.b.mu.Unlock()
		switch {
		case a != nil:
			return *a, nil
		case r.ctx.Err() != nil:
			return agents.Answer{}, r.ctx.Err()
		case silent > most:
			return agents.Answer{}, errSilent
		}
	}
}

// reads is what was said to the agent meanwhile, which it reads as it begins its
// next answer.
func (r *run) reads() []string {
	r.b.mu.Lock()
	defer r.b.mu.Unlock()
	var ids, texts []string
	for _, m := range r.unread {
		ids, texts = append(ids, m.id), append(texts, m.text)
	}
	if r.unread = nil; len(ids) > 0 {
		r.b.put(r.id, stream.MessageConsumed{MessageIDs: ids})
	}
	return texts
}

// awaits is that the agent waits for the person, and what they said to it then.
func (r *run) awaits() []string {
	r.b.mu.Lock()
	r.waits = len(r.unread) == 0
	r.b.mu.Unlock()
	for r.ctx.Err() == nil {
		if got := r.reads(); len(got) > 0 {
			return got
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

// finishes waits until another run is over.
func (r *run) finishes(id string) {
	for over := false; !over; {
		r.b.mu.Lock()
		over = r.b.runs[id].state != ""
		r.on = map[bool]string{false: id}[over]
		r.b.mu.Unlock()
		if !over {
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// quits ends a run that a test has seen enough of.
func (r *run) quits() {
	r.stop()
	time.Sleep(time.Second)
}

// minds knows of what a test says whether it is about the window.
type minds struct {
	sync.Map
	mu   sync.Mutex
	told []act.Sight // of what windows
}

func (m *minds) About(ctx context.Context, said string, front func(context.Context) (act.Sight, error)) bool {
	sight, err := front(ctx)
	if err != nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.told = append(m.told, sight)
	about, _ := m.Load(said)
	return about == true
}

// tells says something that is about the window in front, or not.
func (s *Session) tells(ctx context.Context, text string, about bool) error {
	if m, ok := s.mind.(*minds); ok {
		m.Store(text, about)
	}
	return s.Say(ctx, text)
}

// person answers each question in turn, and says yes once they run out.
type person struct {
	keepOut []string // the apps they have not let agents work in yet
	answers []func(ctx context.Context, q act.Question) act.Answer

	mu    sync.Mutex
	asked []string
	may   []string
	did   []string
	steps []Step   // each as it was begun, then as it was done, then that it is over
	heard []string // what agents said, and that they are done
	seqs  []int64
	lost  []string
	// untold is what no agent was told of, that was not done.
	untold []string
	// reached is how often they heard whom something reached.
	reached int
	does    func(Step) // as each begins and is over, if set
	sees    []string   // the apps they let agents see
	away    bool       // nobody is at the computer
	aloud   []string   // the runs that have something they said aloud, and "not r1" those that they typed to
}

func (p *person) There() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.away
}

func (p *person) Reaches(runs []string, said time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, run := range runs {
		if said.IsZero() || time.Since(said) > time.Minute {
			run = "not " + run
		}
		p.aloud = append(p.aloud, run)
	}
}

func (p *person) NotDone(agent, why string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.untold = append(p.untold, agent+": "+why)
}

func (p *person) Lost(said string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lost = append(p.lost, said+": "+err.Error())
}

func (p *person) Uses(app act.App) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !slices.Contains(p.keepOut, app.Name) || slices.Contains(p.may, app.Name)
}

func (p *person) MaySee(_ context.Context, _ string, app act.App, _ bool) (bool, error) {
	return p.Sees(app), nil
}

func (p *person) Sees(app act.App) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Contains(p.sees, app.Name)
}

func (p *person) NoPictures()                 {}
func (p *person) Waits(string, act.App, bool) {}
func (p *person) Aims(act.Mouse)              {}

func (p *person) MayUse(_ context.Context, _ string, app act.App, _ bool) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.may = append(p.may, app.Name)
	return true, nil
}

func (p *person) Ask(ctx context.Context, q act.Question, _ <-chan act.Question) (act.Answer, error) {
	p.mu.Lock()
	p.asked = append(p.asked, q.Text)
	answer := func(context.Context, act.Question) act.Answer { return act.Answer{Yes: true, Of: q} }
	if len(p.answers) > 0 {
		answer, p.answers = p.answers[0], p.answers[1:]
	}
	p.mu.Unlock()
	return answer(ctx, q), ctx.Err()
}

func (p *person) Comes() {}

func (p *person) Does(s Step) {
	p.mu.Lock()
	p.steps = append(p.steps, s)
	p.mu.Unlock()
	if p.does != nil {
		p.does(s)
	}
}

func (p *person) Did(s Step) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.did, p.steps = append(p.did, s.What), append(p.steps, s)
}

func (p *person) Hears(e agents.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !e.Own {
		p.seqs = append(p.seqs, e.Seq)
	}
	switch is := e.Event.(type) {
	case stream.TextMessageChunk:
		p.heard = append(p.heard, is.Delta)
	case stream.Custom:
		if !e.Own {
			p.heard = append(p.heard, is.Name)
		} else if is.Name == agents.Delivered {
			p.reached++
		}
	case stream.RunFinished:
		p.heard = append(p.heard, e.RunID+" "+string(is.Status))
	}
}

func says(text string) func(context.Context, act.Question) act.Answer {
	return func(_ context.Context, q act.Question) act.Answer { return act.Answer{Said: text, Of: q} }
}

func after(d time.Duration, a act.Answer) func(context.Context, act.Question) act.Answer {
	return func(ctx context.Context, q act.Question) act.Answer {
		select {
		case <-time.After(d):
		case <-ctx.Done():
		}
		a.Of = q
		return a
	}
}

// never is somebody who went away from their computer.
func never(ctx context.Context, _ act.Question) act.Answer {
	<-ctx.Done()
	return act.Answer{}
}

func equal(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n  %s\nwant:\n  %s", what, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}
