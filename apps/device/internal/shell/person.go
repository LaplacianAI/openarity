package shell

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// person is who the agents of a team work for, reached through what is on show
// (session.Person) for as long as this computer is linked to it.
type person struct {
	*Shell
	link context.Context //nolint:containedctx // it is what ends
}

// change changes nothing any more once that is over, however late something of it comes.
func (p person) change(f func()) {
	p.Shell.change(func() {
		if p.link.Err() == nil {
			f()
		}
	})
}

func (p person) note(e Entry) { p.change(func() { p.notes(e) }) }

var _ session.Person = person{}

// asked is a question that waits for them, as it was shown each time it changed.
type asked struct {
	shown []shown
	small string // what it says of itself (Ask.Small)
	got   chan act.Answer
}

type shown struct {
	id int
	q  act.Question
	at time.Time
}

// settles is how long a question has to be on show before a press on a button counts for
// it, or a line that they begin to type. Before that they meant what was there until then.
const settles = 400 * time.Millisecond

// meant is which of the times it was shown they pressed or typed for, or -1.
func (o *asked) meant(d Does) int {
	i := o.at(d.Ask)
	if i >= 0 && time.Duration(d.MS)*time.Millisecond < settles {
		i-- // the one before, or none
	}
	return i
}

// presses is a button of the question that they pressed.
func (s *Shell) presses(d Does) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.open.meant(d)
	if i < 0 {
		return
	}
	s.open.got <- act.Answer{Yes: d.Yes && !d.Later, Later: d.Later, Of: s.open.shown[i].q}
	s.open = nil
}

// at is which time it was shown under a number, or -1.
func (o *asked) at(id int) int {
	if o == nil {
		return -1
	}
	return slices.IndexFunc(o.shown, func(s shown) bool { return s.id == id })
}

// answers is whether something they said is the answer to the question that was on show
// as they began. What is quick is done as ever, and the question stands.
func (s *Shell) answers(said string, d Does, aloud bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.open.meant(d)
	if i < 0 {
		return false
	}
	switch a, quick := understand.To(s.open.shown[i].q, said); quick {
	case understand.None:
		if a.Said != "" && s.open.shown[i].q.Later != "" { // it is for an agent, and what can wait does
			return false
		}
		a.Aloud = aloud
		s.open.got <- a
		s.open = nil
		return true
	case understand.Wait:
		return true
	case understand.Stop, understand.Mute, understand.Down, understand.Up, understand.Back:
	}
	return false
}

// tooSoon is whether they said yes or no to a question before they can have read it. That
// answers nothing, and it is for nobody else: they are asked once more, and told why.
func (s *Shell) tooSoon(said string, d Does) bool {
	return s.anew(said, d, func(o *asked, _ act.Answer) string {
		if o.meant(d) < 0 {
			return "That came before you can have read this. Say it once more."
		}
		return ""
	})
}

// doubts is whether it heard a yes, and is not sure of that. A yes may send something, or
// delete it, so they say it once more.
func (s *Shell) doubts(said string, d Does) bool {
	return s.anew(said, d, func(_ *asked, a act.Answer) string {
		if a.Yes {
			return "It may have heard you wrong. Say it once more."
		}
		return ""
	})
}

// overheard is whether it heard a yes that may be for somebody else (act.Meant): they are not
// muted while they talk to others. A question is asked once more then, and told how to answer.
func (s *Shell) overheard(said string, d Does) bool {
	return s.anew(said, d, func(_ *asked, a act.Answer) string {
		switch {
		case !a.Yes || act.Meant(said, a.Of.Yes):
			return ""
		case act.Named(a.Of.Yes):
			return "Was that for this? Say “yes” then, or what the button says."
		}
		return "Was that for this? Say “yes” then."
	})
}

// anew asks them once more what they said yes or no to, where that is one that does not
// count: not is why.
func (s *Shell) anew(said string, d Does, not func(*asked, act.Answer) string) bool {
	s.mu.Lock()
	o, at := s.open, s.open.at(d.Ask)
	why := ""
	if at >= 0 {
		if a, quick := understand.To(o.shown[at].q, said); quick == understand.None && a.Said == "" {
			why = not(o, a)
		}
	}
	s.mu.Unlock()
	if why == "" {
		return false
	}
	s.change(func() {
		if s.open != o || s.now.Ask == nil {
			return // answered a moment ago
		}
		s.ids++
		again := *s.now.Ask
		again.ID, again.Small = s.ids, strings.TrimSpace(why+" "+o.small)
		s.now.Ask = &again
		o.shown = append(o.shown, shown{again.ID, o.shown[len(o.shown)-1].q, time.Now()})
	})
	return true
}

// turns has them asked one thing at a time, and nothing while they talk. What it gives ends
// the turn.
func (s *Shell) turns(ctx context.Context) (over func(), err error) {
	quit, err := s.asking()
	if err != nil {
		return nil, err
	}
	s.inLine.Add(1)
	select {
	case s.turn <- struct{}{}:
		s.inLine.Add(-1)
	case <-quit:
		s.inLine.Add(-1)
		return nil, errQuit
	case <-ctx.Done():
		s.inLine.Add(-1)
		return nil, ctx.Err()
	}
	over = func() { <-s.turn }
	if err := s.silent(ctx); err != nil {
		over()
		return nil, err
	}
	if quitSince(quit) {
		over()
		return nil, errQuit
	}
	return over, nil
}

func (p person) Ask(ctx context.Context, q act.Question, changed <-chan act.Question) (act.Answer, error) {
	if p.goesAhead(ctx, q) {
		// They may be about to say "but only as a draft". Whoever asked looks after this whether they
		// said something.
		if err := p.silent(ctx); err != nil {
			return act.Answer{}, err
		}
		return act.Answer{Yes: true, Of: q}, nil
	}
	over, err := p.turns(ctx)
	if err != nil {
		return act.Answer{}, err
	}
	defer over()
	as := asks(q)
	as.Small = strings.TrimSpace(as.Small + " " + askedAt(q, time.Now()))
	return p.puts(ctx, as, q, changed)
}

// puts shows a question until they answer it, or nobody wants that any more.
func (s *Shell) puts(ctx context.Context, as *Ask, q act.Question, changed <-chan act.Question) (act.Answer, error) {
	quit, err := s.asking()
	if err != nil {
		return act.Answer{}, err
	}
	o := &asked{got: make(chan act.Answer, 1)}
	show := func(as *Ask, q act.Question) {
		s.change(func() {
			if quitSince(quit) || s.open != nil && s.open != o || len(o.shown) > 0 && s.open == nil {
				return // answered a moment ago
			}
			s.isBack() // or nobody would see it
			s.ids++
			as.ID, s.now.Ask, s.open, o.small = s.ids, as, o, as.Small
			o.shown = append(o.shown, shown{as.ID, q, time.Now()})
		})
	}
	show(as, q)
	defer s.change(func() {
		if s.now.Ask = nil; s.open == o {
			s.open = nil
		}
	})
	for {
		select {
		case <-quit:
			return act.Answer{}, errQuit
		case <-ctx.Done():
			return act.Answer{}, ctx.Err()
		case a := <-o.got:
			return a, nil
		case now := <-changed:
			next := asks(now)
			if next.Again = true; !s.moves(o, next) {
				show(next, now)
			}
		}
	}
}

// moves shows where the button of a question is by now, if nothing else of it changed. It
// is the same question then.
func (s *Shell) moves(o *asked, next *Ask) (same bool) {
	s.mu.Lock()
	was := s.now.Ask
	same = s.open == o && was != nil && was.Title == next.Title && was.Yes == next.Yes && slices.Equal(was.Body, next.Body)
	s.mu.Unlock()
	if same {
		s.change(func() {
			if s.now.Ask == was {
				at := *was
				at.Ring = next.Ring
				s.now.Ask = &at
			}
		})
	}
	return same
}

func (p person) MayUse(ctx context.Context, agent string, app act.App, bare bool) (bool, error) {
	name := Clean(app.Name)
	known := func() (may, asked bool) {
		if may, asked = p.choices.of(name); asked && !may {
			p.note(Entry{Who: Clean(agent), Title: "Agents may not use " + name, Text: "You said not now.", Do: DoApp, Of: name})
		}
		return may, asked
	}
	may, asked := known()
	if may, settled := p.choices.lets(may, asked, time.Now()); settled {
		return may, nil
	}
	over, err := p.turns(ctx)
	if err != nil {
		return false, err
	}
	defer over()
	if may, asked := known(); asked { // for another agent, a moment ago
		return may, nil
	}
	who := cmp.Or(Clean(agent), "An agent")
	q := act.Question{Text: "Let agents use " + name + "?", Yes: "Allow " + name}
	as := &Ask{
		Title: q.Text, Yes: q.Yes, No: "Not now", App: name,
		Body:  []Part{{Text: who + " wants to work there. The words in its window then go to your team’s agent with every request you speak while it is in front, and with typed ones about it. Agents press and type there for you."}},
		Small: "Sending, deleting and paying ask you each time. Passwords are never read.",
	}
	if bare {
		as.Body[0].Text, as.Small = who+" wants to work there. "+name+" tells the system nothing of what is in its window, so your team’s agents work by a picture of it, which goes along with what you say and with each look, and with your mouse.", aPicture
	}
	a, err := p.puts(ctx, as, q, nil)
	if err != nil {
		return false, err
	}
	if a.Said != "" { // another wish, which is neither
		session.Other(ctx)
		if _, team, _ := p.session(); team != nil {
			go p.says(team, a.Said, a.Aloud, nil)
		}
		return false, nil
	}
	p.lends(name, a.Yes)
	if bare && a.Yes {
		p.showsIt(name, true)
	}
	return a.Yes, nil
}

func (p person) Uses(app act.App) bool {
	may, asked := p.choices.of(Clean(app.Name))
	may, _ = p.choices.lets(may, asked, time.Now())
	return may
}

// Comes brings the app back for a run that began by itself, or all it does is refused. Not while they quit, and
// not where no agent may use this computer.
func (p person) Comes() {
	if p.lent() {
		p.change(func() {
			if p.leaving == 0 {
				p.isBack()
			}
		})
	}
}

func (p person) Does(st session.Step) {
	p.change(func() {
		p.now.Talk = slices.DeleteFunc(p.now.Talk, func(e Entry) bool { return e.Kind == Now })
		if st.What != "" {
			p.enter(Entry{Kind: Now, Who: p.by(st), In: Clean(st.App), Text: Clean(st.What)})
		}
	})
}

func (p person) Did(st session.Step) {
	p.change(func() {
		p.now.Talk = slices.DeleteFunc(p.now.Talk, func(e Entry) bool { return e.Kind == Now })
		p.enter(Entry{Kind: Step, Who: p.by(st), In: Clean(st.App), Text: Clean(st.What), MS: st.Took.Milliseconds()})
		p.answered("the first step")
		if p.o.Took != nil {
			p.o.Took("a step", st.Took)
		}
	})
	p.learnsHome(st)
}

// by is who does a step: an agent, or this computer, as people call it.
func (p person) by(st session.Step) string {
	if st.Own {
		return p.named(st.Agent)
	}
	return Clean(st.Agent)
}

func (p person) Lost(said string, err error) {
	why := "" // it may not be known
	if err != nil {
		why = " " + Clean(err.Error())
	}
	p.note(Entry{Title: "That reached nobody", Text: "“" + Clean(said) + "” was not told to anyone, and nothing was done." + why})
}

func (p person) NotDone(agent, why string) {
	p.note(Entry{Who: Clean(agent), Title: "Not all of it was done", Text: Clean(session.ForThem(why))})
}

// Hears shows what comes of the chat. What an agent writes for another is not for them:
// that one says what comes of it.
func (p person) Hears(e agents.Event) {
	p.change(func() {
		p.now.Lost = false
		if e.RunID != "" && !e.Own {
			p.goesOn(e)
		}
		p.hears(e)
	})
}

// goesOn notes who is at work. The lock is held.
func (s *Shell) goesOn(e agents.Event) {
	if is, ok := agents.BehindIn(e); ok && !is.On() {
		return // it may be over while its run waits for them
	}
	switch e.Event.(type) {
	case stream.RunFinished:
		s.runs[e.RunID] = going{}
	case stream.RunWaiting:
		if r := s.runs[e.RunID]; r.on {
			r.waits = e.Seq // until something more comes of it
			s.runs[e.RunID] = r
		}
	default:
		r, known := s.runs[e.RunID]
		if !known {
			r = going{on: true, part: e.Whole != e.RunID}
			s.joins(e.RunID)
		}
		r.waits = 0
		s.runs[e.RunID] = r
	}
	s.now.Busy = s.busy()
}

func (s *Shell) hears(e agents.Event) {
	who, theirs := Clean(e.Agent), e.Whole == e.RunID
	switch is := e.Event.(type) {
	case stream.TextMessageChunk:
		if theirs {
			s.writes(e.RunID, is.MessageID, who, is.Delta)
			s.read(e.RunID, is.MessageID, is.Delta, false)
		}
	case stream.RunFinished:
		s.over(func(l leave) bool { return l.run == e.RunID }) // nobody waits for it any more
		if theirs {
			s.read(e.RunID, "", "", true)
			s.finished(e.RunID, who, is)
		}
		s.out(e.RunID).over = true
		if s.times != nil { // it may have set another time, or something to look for
			s.times.Changed()
			s.looking.Changed()
		}
		s.nothingBehind(e.RunID)
		s.forgetsOut(e.RunID)
	case stream.Said:
		s.speaks(e.RunID, Clean(is.Agent), is.Text)
	case stream.Asked:
		s.asks[s.speaks(e.RunID, Clean(is.Agent), is.Question)] = time.Now() // with a mark at its end or without
	case stream.FileSent:
		s.notes(Entry{Who: who, Title: "Here is " + Clean(is.File.Filename), Text: strings.TrimSpace(Tame(is.Caption) + "\nOpen it on the dashboard.")})
	case stream.ApprovalRequested:
		s.wants(who, e.RunID, is)
	case stream.ApprovalDecided:
		s.over(func(l leave) bool { return l.id == is.ApprovalID })
	case stream.Custom:
		if b, ok := agents.BehindIn(e); ok {
			s.behind(e, b)
		}
		if agents.Resumed(e) {
			s.nothingBehind(e.RunID)
		}
		if is.Name != agents.Delivered {
			return
		}
		for _, to := range agents.ReachOf(is).To {
			if to.Unanswered != "" {
				s.notes(Entry{Who: Clean(to.Agent), Title: Clean(to.Agent) + " does not answer", Text: Clean(to.Unanswered)})
			} else if r, known := s.runs[to.RunID]; to.RunID != "" && (!known || r.waits > 0 && e.Seq >= r.waits) {
				s.runs[to.RunID] = going{on: true, part: r.part}
			}
		}
		s.now.Busy = s.busy()
	}
}

// writes adds to what an agent writes, or begins it. The lock is held.
func (s *Shell) writes(run, message, who, text string) {
	at := slices.IndexFunc(s.now.Talk, func(e Entry) bool { return e.Kind == Agent && e.ID == s.begun[message] })
	if text = Tame(text); at >= 0 {
		s.now.Talk[at].Text += text
		s.mayAsk(s.now.Talk[at])
		return
	}
	// Some begin with a blank, or say nothing else before they work.
	if text = strings.TrimLeftFunc(text, unicode.IsSpace); text != "" {
		s.begun[message] = s.agentSays(run, Entry{Who: who, Text: text})
		s.answered("the first word")
	}
}

// speaks is something that an agent says at once, on show and read out. The lock is held.
func (s *Shell) speaks(run, who, text string) (at int) {
	at = s.agentSays(run, Entry{Who: who, Text: strings.TrimSpace(Tame(text))})
	message := strconv.Itoa(at)
	s.begun[message] = at
	s.read(run, message, text, true)
	return at
}

// agentSays adds what an agent says, or begins to, to what is on show. The lock is held.
func (s *Shell) agentSays(run string, e Entry) int {
	e.Kind = Agent
	e.ID = s.enter(e)
	s.out(run).shown = append(s.out(run).shown, e.ID)
	s.mayAsk(e)
	return e.ID
}

// mayAsk notes whether what an agent said so far asks them something. The lock is held.
func (s *Shell) mayAsk(e Entry) {
	if strings.HasSuffix(strings.TrimSpace(e.Text), "?") {
		s.asks[e.ID] = time.Now()
		return
	}
	delete(s.asks, e.ID)
}

// finished says how a run ended, where what it wrote does not. The lock is held.
func (s *Shell) finished(run, who string, is stream.RunFinished) {
	switch is.Status {
	case stream.StatusCancelled:
		s.notes(Entry{Who: who, Title: who + " stopped"})
	case stream.StatusFailed:
		s.notes(Entry{Who: who, Title: who + " could not finish", Text: Clean(is.Error)})
	case stream.StatusSucceeded:
		out, its := strings.TrimSpace(Tame(is.Output)), s.out(run).shown
		if out == "" || slices.ContainsFunc(s.now.Talk, func(e Entry) bool { return slices.Contains(its, e.ID) && ends(out, strings.TrimSpace(e.Text)) }) {
			return
		}
		s.speaks(run, who, out)
	}
}
