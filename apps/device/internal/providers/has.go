package providers

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
)

// Has is which models one that is somewhere else has at the moment. None is that it does not
// tell.
func (s *Set) Has(ctx context.Context, c Chosen, id string) ([]offer.Model, error) {
	p, a, err := s.opens(c, Choice{By: id})
	if err != nil || p.Has == nil {
		return nil, err
	}
	return p.Has(ctx, a)
}

// hints are what stands in the names of models that do a job, for those of which nobody says
// what they do. They say which are shown first, and never which there are.
var hints = map[Job]*regexp.Regexp{
	Hears:   regexp.MustCompile(`(?i)whisper|transcri|scribe|parakeet|canary|voxtral|nova-?\d|saaras|speech-to-text|(?:^|[^a-z])(?:asr|stt)(?:[^a-z]|$)`),
	Decides: regexp.MustCompile(`(?i)decision|system-?one|(?:^|[^a-z])(?:jev|clef|kev|qev|laya)(?:[^a-z]|$)`),
	Says:    regexp.MustCompile(`(?i)orpheus|kokoro|bulbul|aura-?\d|eleven_|speech-\d|text-to-speech|(?:^|[^a-z])(?:tts|voice|piper|sonic)(?:[^a-z]|$)`),
}

// named is whether something can be the name of a model: it goes into a request, and on show.
func named(name string) bool {
	return name != "" && len(name) <= 200 && strings.IndexFunc(name, func(r rune) bool { return !unicode.IsGraphic(r) }) < 0
}

// othersMost is how many of the others are shown. Of more than that people type a name.
const othersMost = 300

// Models are those that do a job of what one has: the ones known here, and then the newest
// first. Nobody says of the others what they do.
func Models(job Job, known []string, has []offer.Model) (models, others []string) {
	models = slices.Clone(known)
	has = slices.Clone(has)
	slices.SortStableFunc(has, func(a, b offer.Model) int { return cmp.Compare(b.Made, a.Made) })
	for _, m := range has {
		switch {
		case !named(m.Name) || slices.Contains(models, m.Name) || slices.Contains(others, m.Name):
		case m.For == string(job) || m.For == "" && hints[job].MatchString(m.Name):
			models = append(models, m.Name)
		case m.For == "" && len(others) < othersMost:
			others = append(others, m.Name)
		}
	}
	return models, others
}

// Speakers are the voices that one speaks with, as far as it tells.
func Speakers(has []offer.Model) (all []offer.Model) {
	for _, v := range has {
		if v.For == offer.AVoice {
			all = append(all, v)
		}
	}
	return all
}
