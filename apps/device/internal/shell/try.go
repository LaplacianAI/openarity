package shell

import (
	"context"
	"fmt"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

const (
	// tryMost is how long it hears them for a try, as some look for what to say, or is asked.
	tryMost = 15 * time.Second
	// tryLate is how long an ear may take before their agents begin later than they need to.
	tryLate = time.Second
)

// tries has somebody do a job once, before they choose who does it. What they say then goes
// to that one alone: not to their team, and not to who does it otherwise.
func (s *Shell) tries(ctx context.Context, c providers.Chosen, d Does) {
	job := providers.Job(d.For)
	t := Try{For: d.For, By: d.By, Model: d.Text, Went: WentOn}
	s.tried(ctx, t)
	c.Hears, c.Decides = providers.Choice{}, providers.Choice{}
	by, err := s.o.Who.Once(c.With(job, providers.Choice{By: d.By, Model: d.Text}))
	switch {
	case err != nil:
		t.not(err)
		s.tried(ctx, t)
	case job == providers.Decides:
		go s.asksOnce(ctx, by, t)
	case job == providers.Hears && s.o.Microphone != nil:
		select {
		case s.toHear <- wish{once: func() { s.hearsOnce(ctx, by, t) }}:
		case <-ctx.Done():
		}
	}
}

// tried shows how a try goes, unless it is over for them.
func (s *Shell) tried(ctx context.Context, t Try) {
	s.change(func() {
		if ctx.Err() == nil {
			t.Text = s.named(t.Text)
			s.picks.try = &t
			s.offers()
		}
	})
}

// ends is that a try is over for them, if there is one.
func (s *Shell) ends() { s.change(s.endsNow) }

// endsNow is the same. The lock is held.
func (s *Shell) endsNow() {
	if s.picks.ends != nil {
		s.picks.ends()
		s.picks.ends, s.picks.try = nil, nil
		s.offers()
	}
}

// not is why it did not go.
func (t *Try) not(err error) { t.Went, t.Text = WentNot, sentence(Clean(err.Error()))+"." }

// secs is a time as people read it.
func secs(d time.Duration) string {
	return fmt.Sprintf("%.1f s", max(d, 100*time.Millisecond).Seconds())
}

// asksOnce has one decide something.
func (s *Shell) asksOnce(ctx context.Context, by *providers.Set, t Try) {
	most, over := context.WithTimeout(ctx, tryMost)
	defer over()
	took, late, err := understand.Try(most, by.Model())
	t.Went, t.Title, t.Text = WentWell, "It answers", "In "+secs(took)+"."
	switch {
	case err != nil:
		t.Title = ""
		t.not(err)
	case late:
		t.Went, t.Text = WentLate, "In "+secs(took)+". What you say does not wait that long, so this computer decides most of the time."
	}
	s.tried(ctx, t)
}

// hearsOnce has one hear them say something.
func (s *Shell) hearsOnce(ctx context.Context, by *providers.Set, t Try) {
	if ctx.Err() != nil {
		return // it was over before the microphone was free
	}
	on, off := context.WithCancel(ctx)
	defer off()
	sound, err := s.o.Microphone.Listen(on) // they may be asked, and take their time
	if err != nil {
		t.Went, t.Text, t.Do = WentNot, deaf(err).Text, deaf(err).Do
		s.tried(ctx, t)
		return
	}
	defer time.AfterFunc(tryMost, off).Stop()
	t.Went = WentListens
	s.tried(ctx, t)
	h := &speech.Hearing{Ear: by.Ear(), Say: func(h speech.Heard) {
		switch t.Title = h.Words; {
		case !h.Done || h.Failed == nil && h.Words == "": // a noise
		case h.Failed != nil:
			t.not(h.Failed)
			off()
		default:
			took := by.Took(providers.Hears)
			if t.Went, t.Text = WentWell, "Heard in "+secs(took)+"."; took > tryLate {
				t.Went, t.Text = WentLate, "Heard in "+secs(took)+". Your agents start that much later."
			}
			off()
		}
		s.tried(ctx, t)
	}}
	if h.Hear(on, sound); t.Went == WentListens {
		t.Went, t.Title, t.Text = WentNot, "", "It heard nothing. Try again, and say a few words."
		s.tried(ctx, t)
	}
}
