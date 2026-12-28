// Package providers is who does the smaller jobs that people may give to somebody else: to
// hear them, and to make small decisions. It has the list of them, and has the one on this
// computer step in where another does not answer.
package providers

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/cloudflare"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/deepgram"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/elevenlabs"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/openai"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/sarvam"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/systemone"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// All are those that are somewhere else, in the order they are shown.
var All = []offer.Provider{
	sarvam.Provider, deepgram.Provider, elevenlabs.Provider, openai.OpenAI, openai.Groq, openai.Together,
	systemone.TypeSafe, systemone.Ollama, cloudflare.Provider,
	{
		ID: "gateway", Name: "Your gateway", At: true, Has: openai.Has,
		Hears:   &offer.Hears{Says: "LiteLLM, OmniRoute or another address", Ear: openai.Ear},
		Decides: &offer.Decides{Says: "LiteLLM, OmniRoute or another address", Model: systemone.Model},
	},
}

// Job is one of the smaller jobs.
type Job string

const (
	Hears   Job = "hears"
	Decides Job = "decides"
)

// Who a job may be with besides those.
const (
	Here  = "here"  // the one on this computer, which it is where nobody chose
	Rules = "rules" // nobody: the rules decide alone
)

// Choice is who does a job.
type Choice struct {
	By    string `json:"by,omitempty"`
	Model string `json:"model,omitempty"` // none is the first it offers
}

// Chosen is what they chose for all of them. No key is in it (keys.Of).
type Chosen struct {
	Hears   Choice   `json:"hears"`
	Decides Choice   `json:"decides"`
	Speaks  []string `json:"speaks,omitempty"` // speech.How.Languages
	// Nameless is that no name that may come up goes to one that hears them elsewhere.
	Nameless bool `json:"nameless,omitempty"`
	// Where is what one has to know beside its key, by its ID: the address of a gateway, or
	// whose account it is. For is the host that a gateway's
	// key was given for: it goes to no other.
	Where map[string]string `json:"where,omitempty"`
	For   map[string]string `json:"for,omitempty"`
}

// Of is who does a job.
func (c Chosen) Of(job Job) Choice {
	if job == Hears {
		return c.Hears
	}
	return c.Decides
}

// With is the same with another one for a job.
func (c Chosen) With(job Job, by Choice) Chosen {
	if job == Hears {
		c.Hears = by
	} else {
		c.Decides = by
	}
	return c
}

// Set is who does them now. Several goroutines may use it.
type Set struct {
	ear   speech.Ear       // on this computer, or none
	model understand.Model // so is this one
	key   func(provider string) (keys.Secret, error)
	// Told hears of one that is somewhere else once it fails, and once it works again, with
	// no error. It is set before anybody is asked.
	Told func(job Job, who string, err error)
	once bool // this is a try (Once)

	mu      sync.Mutex
	chosen  Chosen
	changed chan struct{} // closed as they choose something else
	hears   *far[speech.Ear]
	decides *far[understand.Model]
	took    map[Job]time.Duration
}

// far is one that is somewhere else.
type far[T any] struct {
	job   Job
	who   string
	by    T
	fails bool // it did not answer the last time, and they were told
	tried bool // since then somebody finds out whether it does again
}

// New has the ones on this computer do all of it, where there are any. key is how a
// provider's key is had (keys.Of).
func New(ear speech.Ear, model understand.Model, key func(string) (keys.Secret, error)) *Set {
	return &Set{ear: ear, model: model, key: key, Told: func(Job, string, error) {}, changed: make(chan struct{}), took: map[Job]time.Duration{}}
}

// Once is one for a try of these: where one that is somewhere else does not answer nobody
// steps in, and it has all the time that it is given.
func (s *Set) Once(c Chosen) (*Set, error) {
	one := New(nil, nil, s.key)
	one.once = true
	if _, away := Find(c.Hears.By); !away {
		one.ear = s.ear
	}
	if _, away := Find(c.Decides.By); !away {
		one.model = s.model
	}
	hears, decides := one.Choose(c)
	return one, cmp.Or(hears, decides)
}

// Find is one of the list.
func Find(id string) (offer.Provider, bool) {
	i := slices.IndexFunc(All, func(p offer.Provider) bool { return p.ID == id })
	if i < 0 {
		return offer.Provider{}, false
	}
	return All[i], true
}

// Choose has others do them from now on. One that cannot, as its key is gone, is left out:
// the one here does that then, and what is wrong comes back.
func (s *Set) Choose(c Chosen) (hearing, deciding error) {
	var hears *far[speech.Ear]
	var decides *far[understand.Model]
	p, a, hearing := s.opens(c, c.Hears)
	if hearing == nil && p.Hears != nil {
		a.Model = cmp.Or(a.Model, first(p.Hears.Models))
		hears = &far[speech.Ear]{job: Hears, who: p.Name, by: p.Hears.Ear(a)}
	}
	p, a, deciding = s.opens(c, c.Decides)
	if deciding == nil && p.Decides != nil {
		a.Model = cmp.Or(a.Model, first(p.Decides.Models))
		decides = &far[understand.Model]{job: Decides, who: p.Name, by: p.Decides.Model(a)}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c.Speaks, c.Where, c.For = slices.Clone(c.Speaks), maps.Clone(c.Where), maps.Clone(c.For)
	s.chosen, s.hears, s.decides = c, hears, decides
	close(s.changed)
	s.changed = make(chan struct{})
	return hearing, deciding
}

// opens is who was chosen, and what opens that one. Of one on this computer both are empty.
func (s *Set) opens(c Chosen, by Choice) (offer.Provider, offer.Access, error) {
	p, is := Find(by.By)
	if !is {
		return p, offer.Access{}, nil
	}
	a := offer.Access{Model: by.Model}
	var err error
	if a.Key, err = s.key(p.ID); err != nil {
		return p, a, err
	}
	where := c.Where[p.ID]
	switch {
	case p.At:
		if a.Address, err = offer.Address(where); c.For[p.ID] != offer.Host(where) {
			a.Key = "" // which is for somebody else
		}
	case a.Key == "":
		err = fmt.Errorf("there is no key for %s", p.Name)
	case p.Account != "" && where == "":
		err = fmt.Errorf("%s has to know your %s", p.Name, p.Account)
	default:
		a.Account = where
	}
	return p, a, err
}

func first(all []string) string {
	if len(all) == 0 {
		return ""
	}
	return all[0]
}

// Chosen is what they chose last.
func (s *Set) Chosen() Chosen {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.chosen
	c.Speaks, c.Where, c.For = slices.Clone(c.Speaks), maps.Clone(c.Where), maps.Clone(c.For)
	return c
}

// Took is how long somebody was at a job the last time, whoever it was. It is nothing before
// anybody was.
func (s *Set) Took(job Job) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.took[job]
}

// done is that somebody did a job.
func (s *Set) done(job Job, began time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.took[job] = time.Since(began)
}

// worked is whether one that is somewhere else answered. Of one that does the job no more by
// now nobody is told.
func worked[T any](s *Set, f *far[T], err error) {
	s.mu.Lock()
	news := f.fails != (err != nil) && (any(f) == any(s.hears) || any(f) == any(s.decides))
	f.fails = err != nil
	s.mu.Unlock()
	if news {
		s.Told(f.job, f.who, err)
	}
}

// failed is whether one did not answer the last time. Nobody waits for it again then before
// it works: find asks it beside that, which finds out, one at a time.
func failed[T any](s *Set, f *far[T], find func()) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f.fails && !f.tried {
		f.tried = true
		go func() {
			find()
			s.mu.Lock()
			defer s.mu.Unlock()
			f.tried = false
		}()
	}
	return f.fails
}

// farMost is how long one that is somewhere else may take before the one on this computer
// does its job. The next look at what they said allows for that (speech.Hearing).
const farMost = 2 * time.Second

// farFor ends once it took so long. A try has all the time that it is given.
func (s *Set) farFor(ctx context.Context) (context.Context, func()) {
	if s.once {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, farMost)
}
