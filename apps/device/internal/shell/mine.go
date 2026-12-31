package shell

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/local"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// Shelf is where the models stand that they get from Hugging Face, beside those that come with
// this app (local.Shelf).
type Shelf interface {
	Look(ctx context.Context, job providers.Job, text string) (local.Found, error)
	Get(ctx context.Context, f hub.File, told func(at int64, waits error)) error
	// Tidy removes what is neither one of these nor one that comes with this app.
	Tidy(got []hub.File) error
	Runs(ctx context.Context, job providers.Job, f hub.File) (own providers.Own, over <-chan error)
}

// Other is a model that is worth to be told of though it is not here.
type Other struct {
	Job  providers.Job
	Name string // "Whisper large v3 turbo"
	File hub.File
	// Licence is as Hugging Face calls it: "mit".
	Licence string
}

// finds looks for a model on Hugging Face and shows what came of it. With no text they look for
// none any more. It does not wait.
func (s *Shell) finds(ctx context.Context, job providers.Job, text string) {
	ctx, end := context.WithCancel(ctx)
	s.change(func() {
		if s.picks.unlooks != nil {
			s.picks.unlooks()
		}
		s.picks.unlooks, s.picks.look = end, nil
		if text != "" {
			s.picks.look = &Look{For: string(job), Text: text, Went: WentOn}
		}
		s.offers()
	})
	if text == "" {
		end()
		return
	}
	go func() {
		defer end()
		is, err := s.o.Shelf.Look(ctx, job, text)
		s.change(func() {
			if ctx.Err() != nil { // they look for something else by now
				return
			}
			s.picks.look = s.shown(job, text, is, err)
			s.offers()
		})
	}()
}

// shown is what they are told of a model that was found. The lock is held.
func (s *Shell) shown(job providers.Job, text string, is local.Found, err error) *Look {
	l := &Look{For: string(job), Text: text, Went: WentNot, Names: is.Names, Licence: Clean(is.Licence), Home: local.AtHome(is.Licence)}
	switch {
	case err != nil:
		l.Unknown, l.Why = true, sentence(Clean(err.Error()))+"."
	case is.Why != "":
		l.Why = Clean(is.Why)
	case len(is.Names) > 0:
		l.Went, l.With = WentWell, is.With
	default:
		l.Went, l.Of, l.Size, l.Page = WentWell, is.File.ID(), size(is.File.Whole()), hub.Page(is.File)
		l.Does = does(job, is.Speech)
		for _, f := range is.Files {
			s.picks.found[f.ID()] = f
			l.Files = append(l.Files, AFile{ID: f.ID(), Name: Clean(f.Name), Size: size(f.Whole())})
		}
	}
	return l
}

// does is what a model does, as they read it.
func does(job providers.Job, speaks []string) string {
	if job != providers.Hears {
		return "small decisions"
	}
	var in []string
	for _, l := range speech.Languages {
		name, _, _ := strings.Cut(l.Name, " (")
		if slices.Contains(speaks, speech.Base([]string{l.Code})) && !slices.Contains(in, name) {
			in = append(in, name)
		}
	}
	if len(in) == 0 || len(in) > 3 {
		return "hearing"
	}
	return "hearing, in " + strings.Join(in, ", ")
}

// size is so many bytes as they read it.
func size(bytes int64) string {
	if bytes >= 1e9 {
		return fmt.Sprintf("%.1f GB", float64(bytes)/1e9)
	}
	return fmt.Sprintf("%d MB", mb(bytes))
}

// file is a model by its name: one that they got, that was found, or that they are told of.
func (s *Shell) file(c providers.Chosen, job providers.Job, id string) (hub.File, bool) {
	if f, is := c.File(job, id); is {
		return f, true
	}
	if i := slices.IndexFunc(s.o.Others, func(o Other) bool { return o.Job == job && o.File.ID() == id }); i >= 0 {
		return s.o.Others[i].File, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, is := s.picks.found[id]
	return f, is && s.picks.look != nil && s.picks.look.For == string(job)
}

// gets has a model come, and stand here from then on, also where that takes until after this
// app was started again.
func (s *Shell) gets(ctx context.Context, c providers.Chosen, job providers.Job, id string) {
	f, is := s.file(c, job, id)
	if !is || s.o.Shelf == nil {
		return
	}
	s.keeps(c.Gets(job, f, true))
	s.comesToo(ctx, f)
}

// comesToo has one of theirs come, unless it does already, and shows how. It does not wait.
func (s *Shell) comesToo(ctx context.Context, f hub.File) {
	id := f.ID()
	ctx, end := context.WithCancel(ctx)
	over, goes := make(chan struct{}), false
	tells := func(is coming) {
		s.change(func() {
			if ctx.Err() == nil {
				s.picks.mine[id] = is
				s.offers()
			}
		})
	}
	s.change(func() {
		if goes = s.picks.stops[id] == nil; goes {
			s.picks.stops[id] = func() { end(); <-over }
			s.picks.mine[id] = coming{of: f.Whole()}
			s.offers()
		}
	})
	if !goes {
		end()
		return
	}
	go func() {
		defer close(over)
		defer end()
		err := s.o.Shelf.Get(ctx, f, func(at int64, waits error) { tells(coming{at: at, of: f.Whole(), waits: waits != nil}) })
		is := coming{at: f.Whole(), of: f.Whole()}
		if err != nil {
			is = coming{of: f.Whole(), why: Clean(err.Error())}
		}
		tells(is)
		s.change(func() {
			if ctx.Err() == nil {
				s.picks.stops[id] = nil
			}
		})
	}()
}

// drops takes one of theirs away. The one that comes with this app does its job then.
func (s *Shell) drops(c providers.Chosen, job providers.Job, id string) {
	f, is := c.File(job, id)
	if !is || s.o.Shelf == nil {
		return
	}
	s.mu.Lock()
	stop := s.picks.stops[id]
	s.mu.Unlock()
	if stop != nil {
		stop() // after which nothing more of it is written
	}
	s.change(func() {
		delete(s.picks.stops, id)
		delete(s.picks.mine, id)
	})
	if c.Of(job) == (providers.Choice{By: providers.Here, Model: id}) {
		c = c.With(job, providers.Choice{By: providers.Here})
	}
	c = c.Gets(job, f, false)
	s.keeps(c)
	if err := s.o.Shelf.Tidy(c.Files()); err != nil {
		s.note(Entry{Title: "It takes its room still", Text: Clean(err.Error())})
	}
}

// here is whether a model of this computer can do its job: the one that comes with this app, or
// one of theirs once all of it is there.
func (s *Shell) here(c providers.Chosen, job providers.Job, id string) bool {
	if id == "" {
		return true
	}
	_, is := c.File(job, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	return is && s.picks.mine[id].there() && s.picks.mine[id].of > 0
}

// mine are the models that stand here beside the one that comes with this app, and those that
// they are told of. The lock is held.
func (s *Shell) mine(job providers.Job, c providers.Chosen) (all []Who) {
	if s.o.Shelf == nil {
		return nil
	}
	named := map[string]string{}
	for _, o := range s.o.Others {
		named[o.File.ID()] = o.Name
	}
	one := func(f hub.File) Who {
		return Who{ID: providers.Here, Of: f.ID(), Name: cmp.Or(named[f.ID()], Clean(local.Called(f))), Says: size(f.Whole()), Page: hub.Page(f), Here: true}
	}
	for _, f := range c.Got[job] {
		w, is := one(f), s.picks.mine[f.ID()]
		if i := s.comes(job); i >= 0 && is.why == "" && c.Of(job) == (providers.Choice{By: providers.Here, Model: f.ID()}) {
			is.why = s.coming[i].why // it is there, and does not run
		}
		switch w.Comes, w.Failed = !is.there() || is.of == 0, is.why != ""; {
		case w.Failed:
			w.Says = sentence(is.why) + "."
		case w.Comes:
			w.Says = is.says(f.Whole())
		}
		all = append(all, w)
	}
	for _, o := range s.o.Others {
		if _, got := c.File(job, o.File.ID()); o.Job == job && !got {
			w := one(o.File)
			w.Gets, w.Licence = true, o.Licence
			all = append(all, w)
		}
	}
	return all
}

// readyIn is how long one of theirs may take until it can be tried. The very first start of an
// engine takes a while.
const readyIn = time.Minute

// ready waits until who does a job on this computer can be asked.
func ready(ctx context.Context, own providers.Own, over <-chan error) error {
	there := func(who any) bool {
		is, comes := who.(interface{ There() bool })
		return who == nil || !comes || is.There()
	}
	late := time.After(readyIn)
	for {
		if there(own.Ear) && there(own.Model) && there(own.Voice) {
			return nil
		}
		select {
		case err := <-over:
			return cmp.Or(err, errors.New("it stopped by itself"))
		case <-late:
			return errors.New("it does not start")
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}
