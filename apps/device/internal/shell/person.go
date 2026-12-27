package shell

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// person is who the agents work for, reached through what is on show (session.Person).
type person struct{ *Shell }

var _ session.Person = person{}

// asked is a question that waits for them, as it was shown each time it changed.
type asked struct {
	shown []shown
	got   chan act.Answer
}

type shown struct {
	id int
	q  act.Question
}

// settles is how long a question has to be on show before a press on a button counts for
// it. Before that they aimed at what was there until then.
const settles = 400 * time.Millisecond

// presses is a button of the question that they pressed.
func (s *Shell) presses(d Does) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.open.at(d.Ask)
	if i >= 0 && time.Duration(d.MS)*time.Millisecond < settles {
		i-- // the one before, or none
	}
	if i < 0 {
		return
	}
	s.open.got <- act.Answer{Yes: d.Yes, Of: s.open.shown[i].q}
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
func (s *Shell) answers(said string, id int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.open.at(id)
	if i < 0 {
		return false
	}
	switch a, quick := understand.To(s.open.shown[i].q, said); quick {
	case understand.None:
		s.open.got <- a
		s.open = nil
		return true
	case understand.Wait:
		return true
	case understand.Stop, understand.Mute, understand.Down, understand.Up, understand.Back:
	}
	return false
}

// turns has them asked one thing at a time. What it gives ends the turn.
func (s *Shell) turns(ctx context.Context) (over func(), err error) {
	select {
	case s.turn <- struct{}{}:
		return func() { <-s.turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p person) Ask(ctx context.Context, q act.Question, changed <-chan act.Question) (act.Answer, error) {
	over, err := p.turns(ctx)
	if err != nil {
		return act.Answer{}, err
	}
	defer over()
	return p.puts(ctx, asks(q), q, changed)
}

// puts shows a question until they answer it, or nobody wants that any more.
func (s *Shell) puts(ctx context.Context, as *Ask, q act.Question, changed <-chan act.Question) (act.Answer, error) {
	o := &asked{got: make(chan act.Answer, 1)}
	show := func(as *Ask, q act.Question) {
		s.change(func() {
			if s.open != nil && s.open != o || len(o.shown) > 0 && s.open == nil {
				return // answered a moment ago
			}
			s.ids++
			as.ID, s.now.Ask, s.open = s.ids, as, o
			o.shown = append(o.shown, shown{as.ID, q})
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

func (p person) MayUse(ctx context.Context, agent string, app act.App) (bool, error) {
	name := clean(app.Name)
	known := func() (may, asked bool) {
		if may, asked = p.choices.of(name); asked && !may {
			p.note(Entry{Who: clean(agent), Title: "Agents may not use " + name, Text: "You said not now.", Do: DoApp, Of: name})
		}
		return may, asked
	}
	if may, asked := known(); asked {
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
	who := cmp.Or(clean(agent), "An agent")
	q := act.Question{Text: "Let agents use " + name + "?", Yes: "Allow"}
	a, err := p.puts(ctx, &Ask{
		Title: q.Text, Yes: "Allow " + name, No: "Not now", App: name,
		Body:  []Part{{Text: who + " wants to work there. Your team’s agents then read its window when you speak about it, and press and type for you."}},
		Small: "Sending, deleting and paying ask you each time. Passwords are never read.",
	}, q, nil)
	if err != nil {
		return false, err
	}
	if a.Said != "" { // another wish, which is neither
		go p.says(context.WithoutCancel(ctx), a.Said)
		return false, nil
	}
	p.lends(name, a.Yes)
	return a.Yes, nil
}

func (p person) Uses(app act.App) bool {
	may, _ := p.choices.of(clean(app.Name))
	return may
}

func (p person) Does(st session.Step) {
	p.change(func() {
		p.now.Talk = slices.DeleteFunc(p.now.Talk, func(e Entry) bool { return e.Kind == Now })
		if st.What != "" {
			p.enter(Entry{Kind: Now, Who: clean(st.Agent), In: clean(st.App), Text: clean(st.What)})
		}
	})
}

func (p person) Did(st session.Step) {
	p.change(func() {
		p.now.Talk = slices.DeleteFunc(p.now.Talk, func(e Entry) bool { return e.Kind == Now })
		p.enter(Entry{Kind: Step, Who: clean(st.Agent), In: clean(st.App), Text: clean(st.What), MS: st.Took.Milliseconds()})
	})
}

func (p person) Lost(said string, err error) {
	why := "" // it may not be known
	if err != nil {
		why = " " + clean(err.Error())
	}
	p.note(Entry{Title: "That reached nobody", Text: "“" + clean(said) + "” was not told to anyone, and nothing was done." + why})
}

func (p person) NotDone(agent, why string) {
	p.note(Entry{Who: clean(agent), Title: "Not all of it was done", Text: clean(session.ForThem(why))})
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
	switch e.Event.(type) {
	case stream.RunFinished:
		s.runs[e.RunID] = false
	case stream.RunWaiting:
		if s.runs[e.RunID] {
			delete(s.runs, e.RunID) // until something more comes of it
		}
	default:
		if _, known := s.runs[e.RunID]; !known {
			s.runs[e.RunID] = true
		}
	}
	s.now.Busy = s.busy()
}

func (s *Shell) hears(e agents.Event) {
	who, theirs := clean(e.Agent), e.Whole == e.RunID
	switch is := e.Event.(type) {
	case stream.TextMessageChunk:
		if theirs {
			s.writes(is.MessageID, who, is.Delta)
		}
	case stream.RunFinished:
		s.over(func(l leave) bool { return l.run == e.RunID }) // nobody waits for it any more
		if theirs {
			s.finished(who, is)
		}
	case stream.Said:
		s.enter(Entry{Kind: Agent, Who: clean(is.Agent), Text: strings.TrimSpace(tame(is.Text))})
	case stream.Asked:
		s.enter(Entry{Kind: Agent, Who: clean(is.Agent), Text: strings.TrimSpace(tame(is.Question))})
	case stream.FileSent:
		s.notes(Entry{Who: who, Title: "Here is " + clean(is.File.Filename), Text: strings.TrimSpace(tame(is.Caption) + "\nOpen it on the dashboard.")})
	case stream.ApprovalRequested:
		s.wants(who, e.RunID, is)
	case stream.ApprovalDecided:
		s.over(func(l leave) bool { return l.id == is.ApprovalID })
	case stream.Custom:
		if is.Name != agents.Delivered {
			return
		}
		for _, to := range agents.ReachOf(is).To {
			if to.Unanswered != "" {
				s.notes(Entry{Who: clean(to.Agent), Title: clean(to.Agent) + " does not answer", Text: clean(to.Unanswered)})
			} else if _, known := s.runs[to.RunID]; to.RunID != "" && !known {
				s.runs[to.RunID] = true
			}
		}
		s.now.Busy = s.busy()
	}
}

// writes adds to what an agent writes, or begins it. The lock is held.
func (s *Shell) writes(message, who, text string) {
	at := slices.IndexFunc(s.now.Talk, func(e Entry) bool { return e.Kind == Agent && e.ID == s.begun[message] })
	if text = tame(text); at >= 0 {
		s.now.Talk[at].Text += text
		return
	}
	// Some begin with a blank, or say nothing else before they work.
	if text = strings.TrimLeftFunc(text, unicode.IsSpace); text != "" {
		s.begun[message] = s.enter(Entry{Kind: Agent, Who: who, Text: text})
	}
}

// finished says how a run ended, where what it wrote does not. The lock is held.
func (s *Shell) finished(who string, is stream.RunFinished) {
	switch is.Status {
	case stream.StatusCancelled:
		s.notes(Entry{Who: who, Title: who + " stopped"})
	case stream.StatusFailed:
		s.notes(Entry{Who: who, Title: who + " could not finish", Text: clean(is.Error)})
	case stream.StatusSucceeded:
		out := strings.TrimSpace(tame(is.Output))
		if out == "" || slices.ContainsFunc(s.now.Talk, func(e Entry) bool { return e.Kind == Agent && strings.TrimSpace(e.Text) == out }) {
			return
		}
		s.enter(Entry{Kind: Agent, Who: who, Text: out})
	}
}

// leave is what an agent may not do in the team without them, until that is answered,
// here or elsewhere.
type leave struct {
	id, run string
	end     context.CancelFunc
}

// wants asks them for leave. The lock is held.
func (s *Shell) wants(who, run string, is stream.ApprovalRequested) {
	ctx, end := context.WithCancel(context.Background())
	if !is.ExpiresAt.IsZero() {
		ctx, end = context.WithDeadline(context.Background(), is.ExpiresAt)
	}
	s.leaves = append(s.leaves, leave{is.ApprovalID, run, end})
	go func() {
		defer s.change(func() { s.over(func(l leave) bool { return l.id == is.ApprovalID }) })
		s.asksLeave(ctx, who, is)
	}()
}

func (s *Shell) asksLeave(ctx context.Context, who string, is stream.ApprovalRequested) {
	over, err := s.turns(ctx)
	if err != nil {
		return
	}
	q := act.Question{Text: cmp.Or(who, "An agent") + " asks: may I? " + clean(is.Tool), Yes: "Yes", Holds: is.Summary}
	a, err := s.puts(ctx, asks(q), q, nil)
	over()
	on := s.session()
	if err != nil || on == nil {
		return
	}
	s.wentWrong(ctx, on.Decide(ctx, is.ApprovalID, a.Yes, a.Said))
}

// over is that nobody waits for some of what they were asked leave for. The lock is held.
func (s *Shell) over(which func(leave) bool) {
	s.leaves = slices.DeleteFunc(s.leaves, func(l leave) bool {
		if which(l) {
			l.end()
			return true
		}
		return false
	})
}
