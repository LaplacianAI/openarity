package shell

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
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
	job, by := providers.Job(d.For), providers.Choice{By: d.By, Model: d.Text}
	t := Try{For: d.For, By: d.By, Model: d.Text, Went: WentOn}
	s.tried(ctx, t)
	f, theirs := c.File(job, d.Text)
	if theirs = theirs && d.By == providers.Here && c.Of(job) != by; theirs {
		s.picks.tries.Go(func() { s.triesTheirs(ctx, t, f) })
		return
	}
	one, err := s.o.Who.Once(alone(c, job, by), s.o.Who.Own())
	switch {
	case err != nil:
		t.not(err)
		s.tried(ctx, t)
	case job == providers.Decides:
		go s.asksOnce(ctx, one, t)
	case job == providers.Says && s.reads != nil:
		go s.speaksOnce(ctx, one, t, c.Speaks)
	case job == providers.Hears && s.o.Microphone != nil:
		select {
		case s.toHear <- wish{once: func() { s.hearsOnce(ctx, one, t) }}:
		case <-ctx.Done():
		}
	}
}

// alone is what they chose, with one who does a job and nobody for the others.
func alone(c providers.Chosen, job providers.Job, by providers.Choice) providers.Chosen {
	c.Hears, c.Decides, c.Says = providers.Choice{}, providers.Choice{}, providers.Choice{}
	return c.With(job, by)
}

// triesTheirs is a try of a model that they got, which runs for that alone, beside the one that
// does the job.
func (s *Shell) triesTheirs(ctx context.Context, t Try, f hub.File) {
	runs, end := context.WithCancel(ctx)
	job := providers.Job(t.For)
	t.Text = "It starts. The first time that takes a while."
	s.tried(ctx, t)
	t.Text = ""
	own, over := s.o.Shelf.Runs(runs, job, f)
	defer func() {
		end()
		for range over { // is closed once its engine has ended, which this app waits for
		}
	}()
	err := ready(ctx, own, over)
	one, not := s.o.Who.Once(alone(s.o.Who.Chosen(), job, providers.Choice{By: t.By, Model: t.Model}), own)
	switch err = cmp.Or(err, not); {
	case err != nil:
		t.not(err)
		s.tried(ctx, t)
	case job == providers.Decides:
		s.asksOnce(ctx, one, t)
	case job == providers.Says:
		if s.reads != nil {
			s.speaksOnce(ctx, one, t, s.o.Who.Chosen().Speaks)
		}
	case s.o.Microphone != nil:
		heard := make(chan struct{})
		select {
		case s.toHear <- wish{once: func() { defer close(heard); s.hearsOnce(ctx, one, t) }}:
			select {
			case <-heard:
			case <-ctx.Done():
			}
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

// samples are what is said at a try, by the first letters of its language.
var samples = map[string]string{
	"en": "This is how your agents sound.", "ta": "உங்கள் முகவர்கள் இப்படித்தான் பேசுவார்கள்.", "hi": "आपके एजेंट ऐसे बोलेंगे।", "te": "మీ ఏజెంట్లు ఇలా మాట్లాడతాయి.",
	"kn": "ನಿಮ್ಮ ಏಜೆಂಟ್\u200cಗಳು ಹೀಗೆ ಮಾತನಾಡುತ್ತವೆ.", "ml": "നിങ്ങളുടെ ഏജന്റുമാർ ഇങ്ങനെയാണ് സംസാരിക്കുക.", "mr": "तुमचे एजंट असे बोलतील.", "bn": "আপনার এজেন্টরা এভাবে কথা বলবে।", "gu": "તમારા એજન્ટ આ રીતે બોલશે.", "pa": "ਤੁਹਾਡੇ ਏਜੰਟ ਇਸ ਤਰ੍ਹਾਂ ਬੋਲਣਗੇ।",
	"es": "Así suenan tus agentes.", "fr": "Voici la voix de vos agents.", "de": "So klingen deine Agenten.", "it": "Ecco la voce dei tuoi agenti.", "pt": "É assim que os seus agentes falam.",
}

// speaksOnce has one say something in a language that they speak, and it has a voice for.
func (s *Shell) speaksOnce(ctx context.Context, by *providers.Set, t Try, speaks []string) {
	in := "en-IN"
	for _, l := range speaks {
		if samples[speech.Base([]string{l})] != "" && by.CanSay(l) {
			in = l
			break
		}
	}
	line := samples[speech.Base([]string{in})]
	t.Went, t.Title = WentSpeaks, line
	s.tried(ctx, t)
	most, over := context.WithTimeout(ctx, tryMost)
	defer over()
	err := s.reads.Once(most, line, by.Voice().Say(most, line, in))
	took := by.Took(providers.Says)
	t.Went, t.Text = WentWell, "It began after "+secs(took)+"."
	switch {
	case err != nil:
		t.Title = ""
		t.not(err)
	case took > tryLate:
		t.Went, t.Text = WentLate, "It began after "+secs(took)+". Answers begin that much later."
	}
	s.tried(ctx, t)
}

// hearsOnce has one hear them say something.
func (s *Shell) hearsOnce(ctx context.Context, by *providers.Set, t Try) {
	if ctx.Err() != nil {
		return // it was over before the microphone was free
	}
	if s.away() {
		return // they quit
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
	h := &speech.Hearing{Ear: by.Ear(), Voices: s.o.Tells, Say: func(h speech.Heard) {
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
