package shell

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// picks is what they chose of who does the smaller jobs, and what is known of them.
type picks struct {
	kept map[string]string        // the last letters of each key that is kept, by whose it is
	has  map[string][]offer.Model // which models one has, as far as it was asked
	asks map[string]func()        // ends that somebody is asked for them
	whys map[providers.Job]string // why the one they chose does not do it
	try  *Try
	ends func() // the try

	tries   sync.WaitGroup      // those by an engine of their own
	look    *Look               // what they look for on Hugging Face
	unlooks func()              // which ends that
	found   map[string]hub.File // what was found there, by its name
	mine    map[string]coming   // how each of those comes that they got, by its name
	stops   map[string]func()   // ends that one of them comes, while it does
}

// picking is something they want of who does the smaller jobs. A try is over with ctx: they may
// want none any more before it began.
type picking struct {
	Does
	ctx context.Context //nolint:containedctx // it is what ends
}

// picked is that they want something else of who does the smaller jobs. It does not wait:
// a key is read and written by another program.
func (s *Shell) picked(ctx context.Context, d Does) {
	switch d.Do {
	case DoTry, DoPick, DoKey, DoWhere:
		s.ends()
	}
	if d.Do == DoTry && d.Yes {
		var end func()
		ctx, end = context.WithCancel(ctx)
		s.change(func() { s.picks.ends = end })
	}
	select {
	case s.toPick <- picking{d, ctx}:
	default: // they pressed it many times
	}
}

// chooses has the smaller jobs done as they chose, and does what they want of that, one
// thing after the other, until ctx ends.
func (s *Shell) chooses(ctx context.Context) {
	if s.o.Who == nil {
		return
	}
	defer s.picks.tries.Wait()
	s.recalls(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case p := <-s.toPick:
			s.pick(ctx, p)
		}
	}
}

// recalls is what they chose before this app was started.
func (s *Shell) recalls(ctx context.Context) {
	c := s.choices.models()
	if len(c.Speaks) == 0 {
		c.Speaks = []string{speech.Speaks(s.o.Locale(ctx))}
	}
	s.takes(c)
	if s.o.Shelf != nil {
		if !s.choices.lost { // or they are on no list, and it would take them all away
			_ = s.o.Shelf.Tidy(c.Files())
		}
		for _, f := range c.Files() {
			s.comesToo(ctx, f)
		}
	}
	for _, p := range providers.All {
		key, err := keys.Of(p.ID)
		switch {
		case err != nil || key == "":
		case p.At && c.For[p.ID] == "": // nobody knows any more for whom it is
			s.unlocks(p.ID, "")
		default:
			s.change(func() { s.picks.kept[p.ID] = key.Last(); s.offers() })
		}
	}
}

// takes has it be as they chose from now on. Whoever cannot do it is told of.
func (s *Shell) takes(c providers.Chosen) {
	not := s.o.Who.Choose(c)
	for _, job := range providers.Jobs {
		s.instead(job, not[job])
	}
}

// instead tells them why whoever they chose does not do a job, and who does meanwhile. With
// no error that one does it again.
func (s *Shell) instead(job providers.Job, err error) {
	s.change(func() {
		s.picks.whys[job] = ""
		s.lacks(job, Entry{})
		if err != nil {
			s.picks.whys[job] = s.named(Clean(err.Error()))
			s.lacks(job, Entry{Title: sentence(Clean(err.Error())), Text: s.meanwhile(job)})
		}
		s.offers()
	})
}

// lacks tells them what is wrong with who does a job, in place of what they were told of
// that before. It stays on show whatever they say next: they were talking as it came. The
// lock is held.
func (s *Shell) lacks(job providers.Job, e Entry) {
	s.now.Talk = slices.DeleteFunc(s.now.Talk, func(e Entry) bool { return e.Do == DoPick && e.Of == string(job) })
	if e.Do, e.Of = DoPick, string(job); e.Title != "" {
		s.notes(e)
	}
}

// meanwhile is who does a job while the one they chose does not. The lock is held.
func (s *Shell) meanwhile(job providers.Job) string {
	i := s.comes(job)
	switch here := i >= 0 && s.coming[i].there(); {
	case job == providers.Says && s.voices(s.o.Who.Chosen().Speaks) != "":
		return "This computer reads out meanwhile."
	case job == providers.Says:
		return "Answers are on the screen meanwhile."
	case job == providers.Hears && here:
		return "This computer hears you meanwhile."
	case job == providers.Hears:
		return "You can type meanwhile."
	case here:
		return "This computer decides meanwhile."
	}
	return "You are asked a little more often meanwhile."
}

// comes is which of the models of this computer does a job, or -1.
func (s *Shell) comes(job providers.Job) int {
	return slices.IndexFunc(s.o.Models, func(m Model) bool { return m.Job == job })
}

// pick does one thing they want.
func (s *Shell) pick(ctx context.Context, d picking) {
	job, c := providers.Job(d.For), s.o.Who.Chosen()
	p, away := providers.Find(d.By)
	d.Text = strings.TrimSpace(d.Text)
	if d.Do == DoPick || d.Do == DoTry && d.Yes {
		if !slices.Contains(providers.Jobs, job) || d.By == providers.Here && !s.here(c, job, d.Text) {
			return
		}
	}
	switch d.Do {
	case DoPick:
		if away || d.By == providers.Here || d.By == providers.Rules && job == providers.Decides {
			s.keeps(c.With(job, providers.Choice{By: d.By, Model: d.Text}))
		}
	case DoHas:
		s.looks(ctx, c, d.By)
	case DoKey:
		if away {
			s.keyed(c, d.By, d.Key)
		}
	case DoWhere:
		if away {
			if c.Where == nil {
				c.Where = map[string]string{}
			}
			c.Where[d.By] = strings.TrimSpace(d.Text)
			if to := offer.Host(d.Text); p.At && to != "" && !s.goesTo(&c, d.By, to) {
				return
			}
			s.change(func() {
				s.unasked(d.By)
				delete(s.picks.has, d.By)
			})
			s.keeps(c)
		}
	case DoSpeak:
		var speaks []string
		for code := range strings.FieldsSeq(d.Text) {
			if slices.ContainsFunc(speech.Languages, func(l speech.Language) bool { return l.Code == code }) && !slices.Contains(speaks, code) && len(speaks) < 2 {
				speaks = append(speaks, code)
			}
		}
		if c.Speaks = speaks; len(speaks) > 0 {
			s.keeps(c)
		}
	case DoNames:
		c.Nameless = !d.Yes
		s.keeps(c)
	case DoRead:
		if c.Quiet = !d.Yes; c.Quiet {
			s.hush()
		}
		s.keeps(c)
	case DoTry:
		if d.Yes {
			s.tries(d.ctx, c, d.Does)
		}
	case DoLook:
		if s.o.Shelf != nil && slices.Contains(providers.Jobs, job) {
			s.finds(ctx, job, d.Text)
		}
	case DoGet:
		s.gets(ctx, c, job, d.Text)
	case DoDrop:
		s.drops(c, job, d.Text)
	}
}

// looks finds out which models one has, and puts them on show. It does not wait. Where that one
// does not tell, those that are known here stay on show.
func (s *Shell) looks(ctx context.Context, c providers.Chosen, by string) {
	ctx, end := context.WithCancel(ctx)
	s.change(func() {
		s.unasked(by)
		s.picks.asks[by] = end
	})
	go func() {
		defer end()
		has, err := s.o.Who.Has(ctx, c, by)
		if err != nil {
			return // they see at a try what is wrong
		}
		s.change(func() {
			if ctx.Err() == nil {
				s.picks.has[by] = has
				s.offers()
			}
		})
	}()
}

// unasked is that nobody waits any more to hear which models one has: that was with another
// key, or at another address. The lock is held.
func (s *Shell) unasked(by string) {
	if end := s.picks.asks[by]; end != nil {
		end()
	}
}

// keeps has it be as they chose from now on, also once this app is started again.
func (s *Shell) keeps(c providers.Chosen) {
	s.takes(c)
	s.kept(s.choices.setModels(c))
}

// goesTo is that a gateway is at some host from now on. A key that was given for another one is
// taken away, and they are told. It is whether that went.
func (s *Shell) goesTo(c *providers.Chosen, by, to string) bool {
	was := c.For[by]
	if c.For == nil {
		c.For = map[string]string{}
	}
	if c.For[by] = to; was == "" || was == to { // or it has none, or they gave it first
		return true
	}
	s.mu.Lock()
	_, kept := s.picks.kept[by]
	s.mu.Unlock()
	if !kept {
		return true
	}
	if !s.unlocks(by, "") {
		return false
	}
	s.note(Entry{Title: "Your key was for " + Clean(was), Text: "It does not go to " + Clean(to) + ". Paste the one for that."})
	return true
}

// unlocks keeps a key, or takes it away with none, and is whether that went.
func (s *Shell) unlocks(by string, key keys.Secret) bool {
	var err error
	if key == "" {
		err = keys.Drop(by)
	} else {
		err = keys.Give(by, key)
	}
	if err != nil {
		s.note(Entry{Title: "Your key was not changed", Text: Clean(err.Error())})
		return false
	}
	s.change(func() {
		s.unasked(by)
		delete(s.picks.has, by)
		if delete(s.picks.kept, by); key != "" {
			s.picks.kept[by] = key.Last()
		}
		s.offers()
	})
	return true
}

// keyed has a key open one from now on, or with none has it open nothing any more: whoever it
// opened does nothing from then on.
func (s *Shell) keyed(c providers.Chosen, by string, key keys.Secret) {
	key = keys.Secret(strings.TrimSpace(string(key)))
	if !s.unlocks(by, key) {
		return
	}
	was := c
	p, _ := providers.Find(by)
	if p.At {
		if c.For == nil {
			c.For = map[string]string{}
		}
		c.For[by] = offer.Host(c.Where[by])
	}
	if key == "" && !p.At {
		for _, job := range providers.Jobs {
			if c.Of(job).By == by {
				c = c.With(job, providers.Choice{})
			}
		}
	}
	if p.At || slices.ContainsFunc(providers.Jobs, func(job providers.Job) bool { return was.Of(job).By == by }) {
		s.keeps(c)
	}
}

// offers puts on show who does the smaller jobs, and who else could. The lock is held.
func (s *Shell) offers() {
	s.now.Coming = s.together(s.coming)
	if s.o.Who == nil {
		return
	}
	c := s.o.Who.Chosen()
	s.now.Models = &Models{Decides: s.work(providers.Decides, c), Speaks: c.Speaks, Languages: speech.Languages, Names: !c.Nameless, Try: s.picks.try, Look: s.picks.look, Shelf: s.o.Shelf != nil, Known: s.choices.names(), Unknown: s.unknown, Spells: !s.choices.asHeard()}
	if s.reads != nil {
		says := s.work(providers.Says, c)
		s.now.Models.Says, s.now.Models.Reads = &says, !c.Quiet
	}
	if s.now.Voice != nil {
		hears := s.work(providers.Hears, c)
		s.now.Models.Hears = &hears
	}
}

// work is who does a job, and who else could: those of this computer first, and of the
// others those made for a country whose languages they do not speak last.
func (s *Shell) work(job providers.Job, c providers.Chosen) Work {
	by := c.Of(job)
	w := Work{By: by.By, Model: by.Model, MS: s.o.Who.Took(job).Milliseconds(), Why: s.picks.whys[job]}
	if i := s.comes(job); i >= 0 && s.o.Models[i].Name != "" {
		w.By = cmp.Or(w.By, providers.Here)
		is := s.coming[i]
		if by.By == providers.Here && by.Model != "" { // that is how theirs comes
			is = coming{}
		}
		w.Who = append(w.Who, Who{ID: providers.Here, Name: s.o.Models[i].Name, Says: is.says(s.o.Models[i].Size), Here: true})
	}
	w.Who = append(w.Who, s.mine(job, c)...)
	if in := s.voices(c.Speaks); job == providers.Says && in != "" {
		w.By = cmp.Or(w.By, providers.Here)
		w.Who = append(w.Who, Who{ID: providers.Here, Name: s.o.Voices, Says: in, Here: true})
	}
	if job == providers.Decides {
		w.By = cmp.Or(w.By, providers.Rules)
		w.Who = append(w.Who, Who{ID: providers.Rules, Name: "Rules only", Says: "No model. You are asked more often", Here: true})
	}
	var others, last []Who
	for _, p := range providers.All {
		who, is := s.who(p, job, c)
		switch {
		case !is:
		case p.At || job == providers.Says && !speaksOne(p, c.Speaks) || p.Hears != nil && p.Hears.For != "" && !slices.ContainsFunc(c.Speaks, func(code string) bool { return strings.HasSuffix(code, "-"+p.Hears.For) }):
			last = append(last, who)
		default:
			others = append(others, who)
		}
	}
	w.Who = slices.Concat(w.Who, others, last)
	return w
}

// speaksOne is whether one has a voice for a language that they speak.
func speaksOne(p offer.Provider, speaks []string) bool {
	return p.Says != nil && slices.ContainsFunc(speaks, func(l string) bool {
		return slices.ContainsFunc(p.Says.Models, func(m string) bool { return p.Says.In(m, l) })
	})
}

// voices is which voices this computer has for what they speak: "Rishi for English, Vani for
// Tamil".
func (s *Shell) voices(speaks []string) string {
	var all []string
	for _, l := range speech.Languages {
		if name := s.o.Who.VoiceFor(l.Code); name != "" && slices.Contains(speaks, l.Code) {
			in, _, _ := strings.Cut(l.Name, " (")
			all = append(all, name+" for "+in)
		}
	}
	return strings.Join(all, ", ")
}

// who is one that is somewhere else, if it does that job.
func (s *Shell) who(p offer.Provider, job providers.Job, c providers.Chosen) (Who, bool) {
	w := Who{ID: p.ID, Name: p.Name, At: p.At, Wants: p.Account, Where: c.Where[p.ID]}
	if p.At {
		w.Wants = "Address"
	}
	w.Last, w.Key = s.picks.kept[p.ID]
	switch {
	case job == providers.Hears && p.Hears != nil:
		w.Says, w.Models = p.Hears.Says, p.Hears.Models
	case job == providers.Decides && p.Decides != nil:
		w.Says, w.Models = p.Decides.Says, p.Decides.Models
	case job == providers.Says && p.Says != nil:
		w.Says, w.Models, w.Voiced = p.Says.Says, p.Says.Models, p.Says.Voiced
		for _, v := range providers.Speakers(s.picks.has[p.ID]) {
			w.Voices = append(w.Voices, AVoice{ID: v.Name, Name: cmp.Or(Clean(v.Called), v.Name), Of: v.Of})
		}
	default:
		return w, false
	}
	w.Models, w.Others = providers.Models(job, w.Models, s.picks.has[p.ID])
	return w, true
}

// says is how much of a model is there, or how large it is.
func (c coming) says(size int64) string {
	switch {
	case c.why != "":
		return "It did not come: " + c.why
	case c.of > 0 && c.at < c.of && c.waits:
		return fmt.Sprintf("%d of %d MB. It goes on once there is internet", mb(c.at), mb(c.of))
	case c.of > 0 && c.at < c.of:
		return fmt.Sprintf("%d of %d MB", mb(c.at), mb(c.of))
	}
	return fmt.Sprintf("%d MB", mb(size))
}

// mb is so many bytes in megabytes.
func mb(bytes int64) int64 { return (bytes + 5e5) / 1e6 }

// sentence is a text that begins as one.
func sentence(text string) string {
	first, n := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[n:]
}
