package shell

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// picks is what they chose of who does the smaller jobs, and what is known of them.
type picks struct {
	kept map[string]string        // the last letters of each key that is kept, by whose it is
	whys map[providers.Job]string // why the one they chose does not do it
	try  *Try
	ends func() // the try
}

// picked is that they want something else of who does the smaller jobs. It does not wait:
// a key is read and written by another program.
func (s *Shell) picked(d Does) {
	select {
	case s.toPick <- d:
	default: // they pressed it many times
	}
}

// chooses has the smaller jobs done as they chose, and does what they want of that, one
// thing after the other, until ctx ends.
func (s *Shell) chooses(ctx context.Context) {
	if s.o.Who == nil {
		return
	}
	s.recalls(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case d := <-s.toPick:
			s.pick(ctx, d)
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
	for _, p := range providers.All {
		if key, err := keys.Of(p.ID); err == nil && key != "" {
			s.change(func() { s.picks.kept[p.ID] = key.Last(); s.offers() })
		}
	}
}

// takes has it be as they chose from now on. Whoever cannot do it is told of.
func (s *Shell) takes(c providers.Chosen) {
	hearing, deciding := s.o.Who.Choose(c)
	s.instead(providers.Hears, hearing)
	s.instead(providers.Decides, deciding)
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
	switch here := s.comes(job) >= 0; {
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
func (s *Shell) pick(ctx context.Context, d Does) {
	job, c := providers.Job(d.For), s.o.Who.Chosen()
	_, away := providers.Find(d.By)
	switch d.Do {
	case DoPick:
		if away || d.By == providers.Here || d.By == providers.Rules && job == providers.Decides {
			s.ends()
			s.keeps(c.With(job, providers.Choice{By: d.By, Model: d.Text}))
		}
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
			s.keeps(c)
		}
	case DoSpeak:
		var speaks []string
		for code := range strings.FieldsSeq(d.Text) {
			if slices.ContainsFunc(speech.Languages, func(l speech.Language) bool { return l.Code == code }) && !slices.Contains(speaks, code) {
				speaks = append(speaks, code)
			}
		}
		if c.Speaks = speaks; len(speaks) > 0 {
			s.keeps(c)
		}
	case DoNames:
		c.Alone = !d.Yes
		s.keeps(c)
	case DoTry:
		s.ends()
		if d.Yes {
			s.tries(ctx, c, d)
		}
	}
}

// keeps has it be as they chose from now on, also once this app is started again.
func (s *Shell) keeps(c providers.Chosen) {
	s.takes(c)
	s.kept(s.choices.setModels(c))
}

// keyed keeps a key, or takes it away. Whoever it opened does nothing from then on.
func (s *Shell) keyed(c providers.Chosen, by string, key keys.Secret) {
	key = keys.Secret(strings.TrimSpace(string(key)))
	var err error
	if key == "" {
		err = keys.Drop(by)
	} else {
		err = keys.Give(by, key)
	}
	if err != nil {
		s.note(Entry{Title: "Your key was not changed", Text: Clean(err.Error())})
		return
	}
	s.ends()
	s.change(func() {
		if delete(s.picks.kept, by); key != "" {
			s.picks.kept[by] = key.Last()
		}
		s.offers()
	})
	was := c
	if p, _ := providers.Find(by); key == "" && !p.At {
		for _, job := range []providers.Job{providers.Hears, providers.Decides} {
			if c.Of(job).By == by {
				c = c.With(job, providers.Choice{})
			}
		}
	}
	if was.Hears.By == by || was.Decides.By == by {
		s.keeps(c)
	}
}

// offers puts on show who does the smaller jobs, and who else could. The lock is held.
func (s *Shell) offers() {
	if s.o.Who == nil {
		return
	}
	c := s.o.Who.Chosen()
	s.now.Models = &Models{Decides: s.work(providers.Decides, c), Speaks: c.Speaks, Languages: speech.Languages, Names: !c.Alone, Try: s.picks.try}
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
	if i := s.comes(job); i >= 0 {
		w.By = cmp.Or(w.By, providers.Here)
		w.Who = append(w.Who, Who{ID: providers.Here, Name: s.o.Models[i].Name, Says: s.coming[i].says(s.o.Models[i].Size), Here: true})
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
		case p.At || p.Hears != nil && p.Hears.For != "" && !slices.ContainsFunc(c.Speaks, func(code string) bool { return strings.HasSuffix(code, "-"+p.Hears.For) }):
			last = append(last, who)
		default:
			others = append(others, who)
		}
	}
	w.Who = slices.Concat(w.Who, others, last)
	return w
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
	default:
		return w, false
	}
	return w, true
}

// says is how much of a model is there, or how large it is.
func (c coming) says(size int64) string {
	switch {
	case c.why != "":
		return "It did not come: " + c.why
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
