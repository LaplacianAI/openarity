package session

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

const (
	// beatEvery is how often an agent that waits for a look is told that this
	// computer is at it.
	beatEvery = 10 * time.Second
	// lateMost is how long an agent waits without that before it takes this
	// computer for asleep. What it wrote longer ago as it is heard, or slept
	// through, it has given up.
	lateMost = 30 * time.Second
	// answerMost is how long the person has for a question: a little less than
	// the five minutes an agent waits, as a yes after them would do what it was
	// told is not done.
	answerMost = 5*time.Minute - 15*time.Second
)

// What an agent is told of why its steps stopped.
const (
	saidNo    = "They said no."
	saidElse  = "They said something else instead, which you get as their next words."
	saidOther = "They did not say yes, but spoke to someone else."
	theySpoke = "They said something before that was done, which you get as their next words."
	stillTalk = "They still talk. Wait for the rest of it, with a look."
	noLeave   = "They do not let agents use this computer."
	// heardOtherwise is why a question from a misheard line is withdrawn.
	heardOtherwise = "What they said was heard wrong, so that was not done."
	// nothingNew stands among what was done: looking a third time shows no more.
	nothingNew = "Waited for something new, and nothing changed since your last look. Do a step, or tell the person what you see"
	noAnswer   = "They did not answer, so that was not done."
	// What of the person's the next step waits for, in words for whoever asks how it goes.
	asksThem = "a question on the screen of this computer waits for their answer"
	hasHands = "they use the mouse, the keys or another app: it goes on once they are in %s and leave the mouse and the keys alone for 2 seconds"
	asleep   = "This computer was asleep or offline, so your steps were not done."
	cutOff   = "Your steps were interrupted on this computer, so not all of them were done."
	halted   = "They stopped all that went on at this computer, so your steps were not done."
)

// forThem is each of these in words for the person.
var forThem = strings.NewReplacer(
	saidNo, "You said no.", saidElse, "You said something else instead.", saidOther, "You spoke to someone else instead.",
	theySpoke, "You said something before that was done.", noLeave, "Agents may not use this computer.", noAnswer, "You did not answer.", awaits, "It waits for your yes.",
	asleep, "This computer was asleep or offline.", cutOff, "It was interrupted.", halted, "You stopped it.",
	heardOtherwise, "It was heard wrong.",
)

// ForThem is why something was not done, as Person.NotDone has it, in words for the
// person.
func ForThem(why string) string { return forThem.Replace(why) }

// What this computer writes in the chat, where it stands as said by its person. So
// nothing that a window says is ever in it: an agent sees that when it looks.
const (
	noYes   = "\n[Said in place of a yes. That step was not done, nor any after it.]"
	notDone = "[From this computer] Not all of your last steps were done. Look to see which, and go on from there."
)

// job is what one run does at this computer, one thing after the other.
type job struct {
	s     *Session
	run   string
	agent string // whose run it is, by name
	bot   string // and by its bot, if that is known; under the session's lock
	from  words  // what it began with
	said  string // what of theirs its steps are for by now, or none
	turn  int    // and which of all they said that is

	// These are under the session's lock.
	app     act.App                 // where it works
	asks    []ask                   // what is to be done
	news    []func(context.Context) // what comes before the next of that, as it came
	busy    bool                    // whether it is being done
	halt    context.CancelFunc      // ends that
	unasked bool                    // whether they may have asked nobody for it, as the server said last
	ended   bool                    // whether nothing more is done for it, as they stopped it
	skipped bool                    // whether something new was with its run by then, and it was not done
	wish    string                  // what they asked of it, or none where it is at work for no words of theirs
	last    bool                    // whether its run is over, and this is the rest of it
	looks   []string                // the looks its agent waits for, or did since this began
	spoke   bool                    // whether something they said is in news
	held    string                  // what of the person's its next step waits for, if it does
	retract context.CancelCauseFunc // takes back what the person is asked for it, while they are
	asksFor []*act.Said             // and what of theirs it had as it asked

	// And these are its own, as it works.
	say   func(*words) // says something, and follows what comes of it
	w     *act.Worker
	list  screen.List // what its agent's numbers are of
	since time.Time   // since when the step goes on, but for what the person took
	// looked is when its agent was shown the window last, or the job began. It sees nothing from before it began.
	looked, began time.Time
	done          []string // what was done that the agent was not told of
	// failed is why nothing more is done until the agent was told, by a look: what
	// it wrote after that counted on it.
	failed string
	// heard is what the person said in place of a yes, by its key, and by its message
	// once that is known. That is all that failed, and the agent is told of it as it
	// reads that (noYes).
	heard string
	// unread is what the person said that the agent has not read yet, by the ids of
	// the messages. Nothing is done before it has.
	unread []string
}

// ask is one thing for a job to do. A step has its number in the chat. The others
// change nothing at the computer.
type ask struct {
	step int64
	do   func(ctx context.Context)
}

// give adds to what is to be done.
func (j *job) give(a ask) {
	j.asks = append(j.asks, a)
}

// first is that something comes before all that is to be done from here on.
func (j *job) first(do func(ctx context.Context)) {
	if !j.ended {
		j.news = append(j.news, do)
	}
}

// interrupt is that something they said comes before all that is to be done. What
// they are asked for the job is no question any more.
func (j *job) interrupt(do func(ctx context.Context)) {
	j.first(do)
	j.spoke = true
	j.takeBack(theySpoke)
}

// end is that nothing more is done for the job, from now on.
func (j *job) end() {
	j.ended, j.asks, j.looks = true, nil, nil
	if j.busy {
		j.halt()
	}
}

// takeBack takes back what the person is asked for the job, if they are.
func (j *job) takeBack(why string) {
	if j.retract != nil {
		j.retract(act.Held(why))
	}
}

// asked is what an event asks of this computer.
func (j *job) asked(a agents.Asked, e agents.Event) {
	if a.Look != "" && !j.ended {
		j.looks = append(j.looks, a.Look)
		j.give(ask{do: func(ctx context.Context) { j.look(ctx, a) }})
	}
	if a.Do == "" {
		return
	}
	slept := j.s.sleeps()
	j.give(ask{step: e.Seq, do: func(ctx context.Context) { j.step(ctx, a.Do, e.Late+slept() > lateMost) }})
}

// work does what is asked of the job until nothing is left.
func (j *job) work(ctx context.Context) {
	defer context.AfterFunc(ctx, j.s.stir)()
	ctx, rest := context.WithCancel(ctx)
	defer rest()
	go j.keep(ctx)
	for {
		do, more := j.s.next(ctx, j)
		if !more {
			return
		}
		do(ctx)
	}
}

// keep tells an agent that waits for a look, again and again, that its steps go
// on, or that the person is asked something here first.
func (j *job) keep(ctx context.Context) {
	tick := time.NewTicker(beatEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		looks, now, held := j.waits()
		for _, look := range looks {
			err := j.s.brain.Answer(ctx, look, agents.Answer{Run: j.run, Still: now, Problem: held})                     // one that is lost is made up for by the next
			if no := new(agents.RefusedError); held != "" && errors.As(err, &no) && no.Status == http.StatusBadRequest { // an older server takes no word of why
				_ = j.s.brain.Answer(ctx, look, agents.Answer{Run: j.run, Still: now})
			}
		}
	}
}

// waits is the looks an agent waits for, what it waits for with them, and what of the person's holds
// that up, if anything does.
func (j *job) waits() (looks []string, still agents.Still, held string) {
	j.s.mu.Lock()
	defer j.s.mu.Unlock()
	if j.retract != nil {
		return slices.Clone(j.looks), agents.Asking, asksThem
	}
	return slices.Clone(j.looks), agents.Working, j.held
}

// worker is the job's hands, in the app that was in front as it began.
func (j *job) worker(ctx context.Context) *act.Worker {
	if j.w == nil {
		if j.from.app.Name == "" {
			j.from.app, _ = j.s.on.Front(context.WithoutCancel(ctx)) // for what is done later as well
		}
		j.w = act.New(j.s.on, asker{j.s.who, j}, j.s.judge, j.from.app, j.from.theirs)
		if len(j.from.uttered) > 0 {
			j.w.For(j.from.uttered)
		}
		j.s.mu.Lock()
		if j.s.knows == nil {
			j.s.knows = act.New(j.s.on, nil, nil, act.App{}, "") // that alone, and no pictures of a job that is over
		}
		j.w.Shares(j.s.knows)
		j.s.mu.Unlock()
		if j.from.saw != nil {
			j.w.Saw(j.from.saw)
		}
	}
	return j.w
}

// step does one step, unless one before it was not done.
func (j *job) step(ctx context.Context, do string, late bool) {
	j.comes()
	if j.failed == "" && writes(do) {
		switch done, more := j.hearsOut(ctx); {
		case !done:
			j.failed = stillTalk
		case more: // it was written before that was known
			j.failed = theySpoke
		}
	}
	switch {
	case j.failed != "":
		return
	case len(j.unread) > 0:
		j.failed = theySpoke
		return
	case late:
		j.failed = asleep
		return
	case !j.s.allowed():
		j.failed = noLeave
		return
	}
	line := make(chan string, 1)
	line <- do
	close(line)
	on := j.worker(ctx)
	j.since = time.Now()
	j.s.who.Does(Step{Agent: j.agent, App: on.App().Name, What: act.Soon(j.list, do)})
	r := on.Run(ctx, j.list, line, nil)
	j.s.who.Does(Step{})
	j.s.steps()
	j.list, j.done = r.List, append(j.done, r.Done...)
	switch r.Next {
	case act.Heard:
		w := &words{key: agents.NewKey(), text: r.Text + noYes, theirs: r.Text, said: saidIf(r.Aloud), app: j.w.App(), bot: j.s.botOf(j)}
		j.failed, j.heard = saidElse, w.key
		j.say(w)
	case act.Refused:
		j.failed = saidNo
	case act.Failed, act.Unknown:
		j.failed = r.Text
	case act.More, act.Look, act.See, act.Answered:
		if r.Next != act.More || r.Words != "" {
			j.failed = screen.Quote(do, lineMost/2) + " is no step."
		}
	case act.Stopped:
		j.fails(cutOff)
	}
}

// fails is that nothing more is done until the agent was told why.
func (j *job) fails(why string) { j.failed, j.heard = why, "" }

// hears is that the person said something for this run, which it has yet to read as
// message, or has read where that is "".
// A name or a site in it is theirs, as what they began with is, and the work goes
// on where they are.
func (j *job) hears(ctx context.Context, w *words, message string) {
	j.carries(w)
	on := j.worker(ctx)
	on.Hears(w.uttered...)
	if w.saw != nil {
		on.Saw(w.saw) // the picture that went with these, which its agent points in from now
	}
	if j.from.theirs += " " + w.theirs; w.instead { // what was said before that may be the wrong one
		j.from.theirs = w.theirs
	}
	j.s.mu.Lock()
	if j.wish != "" && !w.ours {
		if j.wish += " " + w.theirs; w.instead {
			j.wish = w.theirs
		}
	}
	j.s.mu.Unlock()
	switch {
	case w.ours:
	case w.turn() == j.turn || w.instead || understand.Corrects(w.theirs):
		j.said, j.turn = w.theirs, w.turn()
	default: // it may go on with what they said before
		j.said = ""
	}
	if w.here && w.app.Name != "" {
		on.At(w.app)
	}
	if w.here || w.about {
		j.list = screen.List{} // it may go by the one that came with these
	}
	if message != "" {
		j.unread = append(j.unread, message)
	}
	if j.heard == w.key {
		j.heard = message
	}
}

// wishes notes what they ask of it. The session's lock is held.
func (j *job) wishes(w *words) {
	if j.wish = w.theirs; w.ours {
		j.wish = ""
	}
}

// begins is that the run began with what they said, or with what this computer told
// its agent. That may be known only after its first step came, which waited.
func (j *job) begins(w *words) {
	j.from, j.list = *w, w.list
	if j.said, j.turn = w.theirs, w.turn(); w.ours {
		j.said = ""
	}
	if j.w != nil && w.saw != nil {
		j.w.Saw(w.saw)
	}
	j.carries(w)
}

// carries is that what a run before this one did here, and what it did not, is for this
// one to tell its agent, beside what it has to tell itself.
func (j *job) carries(w *words) {
	if j.also(w.failed) {
		j.done = append(slices.Clone(w.done), j.done...)
	}
}

// learns is that its agent has to hear first of words that got lost, where it goes by
// something from before that.
func (j *job) learns() { j.also(j.s.missed(j.run)) }

// also is one more thing that its agent is to be told first, if there is any.
func (j *job) also(why string) bool {
	if why == "" {
		return false
	}
	j.fails(strings.TrimSpace(j.failed + " " + why))
	return true
}

// answered is that what they said answers what the run asked, and stops nothing:
// it has read it.
func (j *job) answered(ctx context.Context, w *words) {
	j.hears(ctx, w, w.key)
	j.reads([]string{w.key})
}

// passed is that what they said is for others. Again is that its agent has it all the
// same, in its next run. Where they said it in place of a yes that one reads there what
// was not done (noYes), which holds for the rest that this run wrote.
func (j *job) passed(w *words, again bool) {
	if j.heard == w.key && !again {
		j.fails(saidOther)
	}
}

// reads is that the run has read some messages, before what it writes next.
func (j *job) reads(messages []string) {
	j.unread = slices.DeleteFunc(j.unread, func(m string) bool { return slices.Contains(messages, m) })
	if j.heard != "" && slices.Contains(messages, j.heard) {
		j.failed, j.heard = "", ""
	}
}

// look tells the agent what was done, and why it stopped if it did, and shows it
// the window as it is now, which its numbers are of from here on, and what it points in. To be shown how it
// looked before it waits for nothing new.
func (j *job) look(ctx context.Context, asked agents.Asked) {
	j.comes()
	a := agents.Answer{Run: j.run, Problem: j.failed}
	for _, did := range j.done[max(0, len(j.done)-doneMost):] {
		a.Done = append(a.Done, cut(did, lineMost))
	}
	j.list = screen.List{}
	if done, _ := j.hearsOut(ctx); !done && j.failed == "" {
		a.Problem = stillTalk
	}
	var sight act.Sight
	var err error
	began := time.Now()
	if len(a.Done) == 0 && a.Problem == "" && !asked.Picture && !asked.Before() && j.s.allowed() && !j.worker(ctx).Changes(ctx, j.hasNews) {
		a.Done = []string{nothingNew}
	}
	if j.s.allowed() {
		began = time.Now()
		sight, err = j.worker(ctx).Look(ctx, asked.Picture)
		j.s.took("a look", began)
		if sight.NoPicture != "" { // else nobody knows why an agent says that it sees nothing
			why := strings.ReplaceAll(strings.TrimSuffix(sight.NoPicture, "."), sight.App.Name, "the app")
			j.s.took(strings.ToLower(why[:1])+why[1:], began)
		}
		a.Moments = j.s.then(j.worker(ctx).App(), j.began, asked)
	}
	switch window, picture := shown(sight); {
	case !j.s.allowed(): // or no more, by the time it was read
		a.Problem, a.Moments, sight = noLeave, nil, act.Sight{}
	case err != nil:
		a.Problem = strings.TrimSpace(a.Problem + " " + err.Error())
	default:
		news, said := j.s.between(sight.App, j.began, j.looked)
		if window = news + window; said && slices.Equal(a.Done, []string{nothingNew}) {
			a.Done = nil // something came, and is gone again
		}
		a.Screen, a.Picture = &window, picture
	}
	a.Problem = cut(a.Problem, lineMost)
	if j.s.brain.Answer(ctx, asked.Look, a) != nil {
		return // it is told with its next look
	}
	if a.Screen != nil {
		j.worker(ctx).Told(sight)
		j.looked = began
	}
	j.list, j.done, j.failed, j.heard, j.unread = sight.List, nil, "", "", nil
}

// talksMost is how long an agent waits at most for the rest of what they say.
const talksMost = 20 * time.Second

// writes is whether a step puts something somewhere, or does more than go to a place: on half a sentence
// that waits, whoever wrote it. To search is to go somewhere. A press that sends or deletes is asked about,
// which waits as well.
func writes(do string) bool {
	s, err := steps.Parse(do)
	if err != nil {
		return false
	}
	switch s.Verb { //nolint:exhaustive // the others go somewhere, or look
	case steps.Type, steps.Enter:
		return !strings.HasPrefix(strings.ToLower(s.On.Name), "search")
	case steps.Add, steps.Key, steps.Menu, steps.Drag:
		return true
	}
	return false
}

// hearsOut waits until they said all of what the job goes by, and that is with its agent: with half a
// sentence it would go on wrongly. It tells whether they are done, and whether more came as it waited.
func (j *job) hearsOut(ctx context.Context) (over, more bool) {
	ctx, done := context.WithTimeout(ctx, talksMost)
	defer done()
	defer context.AfterFunc(ctx, j.s.stir)()
	j.s.mu.Lock()
	defer j.s.mu.Unlock()
	for first := j.half(); first != nil; first = j.half() {
		if ctx.Err() != nil || j.ended {
			return false, false
		}
		j.s.turn.Wait()
		more = more || first.more
	}
	return true, more
}

// half is the first words it goes by, where they still go on with them or the rest is on its way, or none.
// The lock is held.
func (j *job) half() *words {
	// A run that was handed the work may be heard of where nobody can tell what it goes by. It may be these.
	unknown := j.from.key == "" && len(j.from.uttered) == 0
	mine := func(w *words) bool {
		return w != nil && (w.key == j.from.key || slices.Contains(w.runs, j.run) || unknown && !w.ours || // or one that was handed the work
			len(w.uttered) > 0 && len(j.from.uttered) > 0 && w.uttered[0] == j.from.uttered[0])
	}
	for _, w := range j.s.halves {
		if mine(w) {
			return w
		}
	}
	for _, w := range j.s.aloft {
		if mine(w.on) {
			return w.on
		}
	}
	return nil
}

// hasNews is whether something came that is to be done before anything else.
func (j *job) hasNews() bool {
	j.s.mu.Lock()
	defer j.s.mu.Unlock()
	return len(j.news) > 0
}

// comes tells them of a run that nobody may have asked for, as it may find the app not on show.
func (j *job) comes() {
	if j.forNobody() {
		j.s.who.Comes()
	}
}

// forNobody is whether they may have asked nobody for its work: it began at a time, or as something was there that they
// wait for. What of it needs a yes is always asked, whatever they let agents do by themselves, as they may be away.
func (j *job) forNobody() bool {
	j.s.mu.Lock()
	defer j.s.mu.Unlock()
	return j.unasked
}

// over is that the run ended as its agent meant it to. It may have promised what
// was not done. So it is told, once, where the person reads it too. The person is
// told of one that was handed the work or that they asked for nothing, has given up on this computer, or may not
// use it any more: with a word to it the work would go on, out of nowhere.
func (j *job) over(ctx context.Context) {
	switch bot := j.s.botOf(j); {
	case j.failed == "", j.heard != "", j.failed == awaits:
	case bot == "", j.from.ours, j.forNobody(), j.failed == asleep, !j.s.allowed():
		j.s.who.NotDone(j.agent, j.failed)
	default:
		j.say(&words{
			key: agents.NewKey(), text: notDone, theirs: j.from.theirs, ours: true, bot: bot, uttered: j.worker(ctx).Said(),
			app: j.worker(ctx).App(), done: j.done, failed: j.failed,
		})
	}
}

// onlooker is the person where a window is only looked at, in an app that they let
// agents use, and nothing is done.
type onlooker struct{ Person }

func (o onlooker) MayUse(_ context.Context, app act.App, _ bool) (bool, error) {
	return o.Uses(app), nil
}

func (o onlooker) MaySee(_ context.Context, app act.App, _ bool) (bool, error) {
	return o.Sees(app), nil
}
func (onlooker) Still(context.Context) error { return act.Held(noLeave) }
func (onlooker) Did(string)                  {}
func (onlooker) NoPictures()                 {}
func (onlooker) Waits(act.App, bool)         {}

// asker is the person, as a job asks them: for as long as its agent waits, and
// until something takes the question back.
type asker struct {
	Person
	j *job
}

func (a asker) Ask(ctx context.Context, q act.Question, changed <-chan act.Question) (out act.Answer, err error) {
	q.Unasked = a.j.forNobody()
	s, bot := a.j.s, a.j.s.botOf(a.j)
	switch {
	case s.goesBy(bot, q):
		return act.Answer{Yes: true, Of: q}, nil
	case s.waitsFor(bot, q) && !s.who.There():
		return out, act.Held(awaits)
	}
	err = a.j.asking(ctx, func(ctx context.Context) error {
		out, err = a.Person.Ask(ctx, q, changed)
		return err
	})
	a.j.since = time.Now()
	if errors.Is(err, act.Held(noAnswer)) {
		return out, a.j.keeps(bot, &Kept{deed: q, ask: func(ctx context.Context, k *Kept) (act.Answer, error) {
			again := q
			again.Asked, again.Agent, again.Item = k.at, k.Agent, screen.Item{} // it may stand elsewhere by now, or nowhere
			return a.Person.Ask(ctx, again, nil)
		}})
	}
	if err == nil {
		s.settled(bot, Kept{deed: q}, Kept{deed: out.Of})
	}
	if err != nil || !out.Yes {
		return out, err
	}
	// They may be done talking while the rest of it is not on its way yet: "… but only as a draft".
	switch done, more := a.j.hearsOut(ctx); {
	case !done:
		return act.Answer{}, act.Held(stillTalk)
	case more:
		return act.Answer{}, act.Held(theySpoke)
	}
	return out, nil
}

// Did is of the step that goes on. One may do several things, one after the other.
func (a asker) Did(what string) {
	now := time.Now()
	a.Person.Did(Step{Agent: a.j.agent, App: a.j.w.App().Name, What: what, Took: now.Sub(a.j.since), Opened: a.j.w.Opened(), Said: a.j.said, Turn: a.j.turn})
	a.j.since = now
}

// Still is where all that came before a step is seen at the last moment. While
// something they say is on its way it waits: that may be a "no, wait". Its agent
// gives up on a computer that falls asleep over that, whatever they said yes to.
func (a asker) Still(ctx context.Context) error {
	s := a.j.s
	s.mu.Lock()
	defer s.mu.Unlock()
	slept := s.sleeps()
	defer context.AfterFunc(ctx, func() { // whoever waits here hears of it
		s.mu.Lock()
		defer s.mu.Unlock()
		s.turn.Broadcast()
	})()
	for len(s.aloft) > 0 && ctx.Err() == nil {
		s.turn.Wait()
	}
	switch {
	case ctx.Err() != nil:
		return act.Held(cutOff)
	case slept() > lateMost:
		return act.Held(asleep)
	case a.j.spoke:
		return act.Held(theySpoke)
	case !s.leave:
		return act.Held(noLeave)
	}
	return nil
}

func (a asker) MayUse(ctx context.Context, app act.App, bare bool) (bool, error) {
	return a.may(ctx, app, bare, false, a.Person.MayUse)
}

func (a asker) MaySee(ctx context.Context, app act.App, bare bool) (bool, error) {
	return a.may(ctx, app, bare, true, a.Person.MaySee)
}

func (a asker) may(ctx context.Context, app act.App, bare, sees bool, ask func(context.Context, string, act.App, bool) (bool, error)) (may bool, err error) {
	err = a.j.asking(ctx, func(ctx context.Context) error {
		may, err = ask(ctx, a.j.agent, app, bare)
		return err
	})
	a.j.since = time.Now()
	bot := a.j.s.botOf(a.j)
	if errors.Is(err, act.Held(noAnswer)) {
		return false, a.j.keeps(bot, &Kept{app: app.Name, sees: sees, ask: func(ctx context.Context, k *Kept) (act.Answer, error) {
			yes, err := ask(ctx, k.Agent, app, bare)
			return act.Answer{Yes: yes}, err
		}})
	}
	if err == nil {
		a.j.s.settled(bot, Kept{app: app.Name, sees: sees})
	}
	return may && err == nil, err
}

func (a asker) Waits(app act.App, yes bool) {
	a.j.s.mu.Lock()
	if a.j.held = ""; yes {
		a.j.held = fmt.Sprintf(hasHands, app.Name)
	}
	a.j.s.mu.Unlock()
	a.Person.Waits(a.j.agent, app, yes)
}

// asking has the person asked something by ask. The time they have for it goes by
// the clock on the wall. A question that slept with its computer is over before that:
// its agent may have heard nothing of it yet, and waits less long then.
func (j *job) asking(ctx context.Context, ask func(ctx context.Context) error) error {
	ctx, retract := context.WithCancelCause(ctx)
	defer retract(nil)
	most := answerMost
	if !j.s.who.There() {
		most = awayMost
	}
	until, slept := j.s.wall().Add(most), j.s.sleeps()
	over := func() error {
		switch {
		case slept() > lateMost:
			return act.Held(asleep)
		case j.s.wall().After(until):
			return act.Held(noAnswer)
		}
		return nil
	}
	j.s.asks(j, retract)
	defer j.s.asks(j, nil)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if why := over(); why != nil {
					retract(why)
				}
			}
		}
	}()
	err := ask(ctx)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if why := over(); why != nil {
		return why
	}
	return err
}
