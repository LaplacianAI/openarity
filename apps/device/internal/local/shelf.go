package local

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
)

// Shelf is where the models stand that people got from Hugging Face, beside those that come
// with this app.
type Shelf struct {
	Site   hub.Site
	Folder string
	Memory int64 // of this computer, in bytes
	// By is what runs a model that does a job, or none where the engine for that is not there.
	By func(job providers.Job) *Kept
	// Own are the models that come with this app.
	Own []hub.File
}

// Found is what there is of a model on Hugging Face, before anything of it comes here.
type Found struct {
	File    hub.File   // the one to take of
	Files   []hub.File // those that run here
	Licence string
	Speech  []string // the languages it is for, by their first letters. None is all, or that it does not say
	Why     string   // or it does not run here, and why
	Names   []string // or, where no model was named, some that run
}

const (
	finds   = 12 // so many are looked at
	namesIn = 5  // and so many of them are told
)

// Look finds out whether a model does a job here: one that is named (hub.Named), or some with
// these words in their names.
func (s *Shelf) Look(ctx context.Context, job providers.Job, text string) (Found, error) {
	repo, name, named := hub.Named(text)
	if !named {
		return s.finds(ctx, job, text)
	}
	r, err := s.Site.Look(ctx, repo)
	if err != nil {
		return Found{}, err
	}
	is := Found{Licence: r.Licence, Speech: r.Speech}
	if is.Files, is.Why = Runs(job, r); is.Why != "" {
		return is, nil
	}
	is.File = Fits(is.Files, s.Memory)
	if name != "" {
		i := slices.IndexFunc(is.Files, func(f hub.File) bool { return f.Name == name })
		if i < 0 {
			is.Files, is.Why = nil, "That file does not run here. Others there do: write "+repo+" alone."
			return is, nil
		}
		is.File = is.Files[i]
	}
	if job == providers.Hears {
		begins, err := s.Site.Begins(ctx, is.File, Heads)
		if err != nil {
			return Found{}, err
		}
		switch english, err := Whispers(begins); {
		case err != nil:
			is.Why = strings.ToUpper(err.Error()[:1]) + err.Error()[1:] + "."
		case english:
			is.Speech = []string{"en"}
		}
	}
	room := hub.Fits(s.Folder, is.File)
	switch {
	case is.Why != "":
	case r.Asks:
		is.Why = "It wants you to agree to its terms on Hugging Face first, with an account there. This app has none."
	case is.File.Size > s.Memory/4*3:
		is.Why = fmt.Sprintf("It takes %.0f GB of memory, and there are %.0f.", float64(is.File.Size)/1e9, float64(s.Memory)/(1<<30))
	case room != nil:
		is.Why = strings.ToUpper(room.Error()[:1]) + room.Error()[1:] + "."
	}
	return is, nil
}

// finds is some models that do a job here, with these words in their names, or with the first
// of them where there is none with all.
func (s *Shelf) finds(ctx context.Context, job providers.Job, text string) (Found, error) {
	kind := "gguf"
	if job == providers.Hears {
		kind = "ggml"
	}
	for words := strings.Fields(text); len(words) > 0; words = words[:len(words)-1] {
		names, err := s.Site.Find(ctx, strings.Join(words, " ")+" "+kind, finds)
		if err != nil {
			return Found{}, err
		}
		run := make([]bool, len(names))
		var all sync.WaitGroup
		for i, name := range names {
			all.Go(func() {
				r, err := s.Site.Look(ctx, name)
				files, _ := Runs(job, r)
				run[i] = err == nil && len(files) > 0 && !r.Asks
			})
		}
		all.Wait()
		var is Found
		for i, name := range names {
			if run[i] && len(is.Names) < namesIn {
				is.Names = append(is.Names, name)
			}
		}
		if len(is.Names) > 0 || ctx.Err() != nil {
			return is, ctx.Err()
		}
	}
	return Found{Why: "Nothing that runs here has that in its name."}, nil
}

// Get has a model come (hub.Get).
func (s *Shelf) Get(ctx context.Context, f hub.File, told func(at int64, waits error)) error {
	_, err := hub.Get(ctx, f, s.Folder, told)
	return err
}

// Drop takes one away.
func (s *Shelf) Drop(f hub.File) error { return hub.Drop(s.Folder, f) }

// Tidy removes what is on no list: neither of this app nor of what they got.
func (s *Shelf) Tidy(got []hub.File) { hub.Tidy(s.Folder, slices.Concat(s.Own, got)) }

// Runs has a model that is there do its job for as long as ctx, for a try. How it ends is told
// once it does.
func (s *Shelf) Runs(ctx context.Context, job providers.Job, f hub.File) (own providers.Own, over <-chan error) {
	ended := make(chan error, 1)
	by := s.By(job)
	if by == nil {
		ended <- errors.New("nothing runs such a model here")
		return own, ended
	}
	told := func(int64, error) {}
	if job == providers.Hears {
		w := &Whisper{Kept: by}
		own.Ear = w
		go func() { ended <- w.Run(ctx, f, told) }()
	} else {
		m := &Small{Kept: by}
		own.Model = m
		go func() { ended <- m.Run(ctx, f, told) }()
	}
	return own, ended
}

// Called is what a model is called on a list: by its file, or by where it is where any file is
// called like that.
func Called(f hub.File) string {
	name := strings.TrimPrefix(strings.ToLower(f.Name[strings.LastIndexByte(f.Name, '/')+1:]), "ggml-")
	name = name[:max(0, strings.LastIndexByte(name, '.'))]
	if name == "model" || name == "" {
		name = ""
	}
	return cmp.Or(name, f.Repo[strings.IndexByte(f.Repo, '/')+1:])
}
