package providers

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// speaker is a voice that a test plays: its sound is its name, a letter at a time.
type speaker struct {
	name   string
	first  time.Duration
	err    error // in place of its first sound, or once some was heard
	cut    bool
	speaks string // the languages, by their first letters
	asked  []string
	ended  int
}

func (s *speaker) For(language string) string {
	if slices.Contains(strings.Fields(s.speaks), speech.Base([]string{language})) {
		return s.name
	}
	return ""
}

func (s *speaker) Say(ctx context.Context, words, language string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		s.asked = append(s.asked, language+" "+words)
		select {
		case <-time.After(s.first):
		case <-ctx.Done():
			s.ended++
			yield(nil, &offer.Error{Who: s.name})
			return
		}
		if s.err != nil && !s.cut {
			yield(nil, s.err)
			return
		}
		for i, r := range s.name {
			if s.cut && i == 1 {
				yield(nil, s.err)
				return
			}
			if !yield([]byte(string(r)), nil) {
				s.ended++
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}

func heard(t *testing.T, v speech.Voice, language string) (sound string, first time.Duration, err error) {
	t.Helper()
	began := time.Now()
	for piece, err := range v.Say(t.Context(), "Hello.", language) {
		if err != nil {
			return sound, first, err
		}
		if sound == "" {
			first = time.Since(began)
		}
		sound += string(piece)
	}
	return sound, first, nil
}

// Whom they chose speaks where it has a voice for that language, and is quick enough. Else a
// voice of this computer does, if there is one.
func TestWhoReadsItOut(t *testing.T) {
	t.Parallel()
	no, english := errors.New("no"), "en"
	for name, c := range map[string]struct {
		there, here *speaker
		in          string
		want        string
		first       time.Duration
		fails, told string
	}{
		"it speaks":                      {&speaker{name: "far", first: time.Second, speaks: "en ta"}, &speaker{name: "here", speaks: english}, "ta-IN", "far", time.Second, "", ""},
		"it does not speak that":         {&speaker{name: "far", speaks: "de"}, &speaker{name: "here", speaks: english}, "en-IN", "here", 0, "", ""},
		"it takes long":                  {&speaker{name: "far", first: time.Minute, speaks: english}, &speaker{name: "here", first: 300 * time.Millisecond, speaks: english}, "en-IN", "here", 2300 * time.Millisecond, "", "says far: far does not answer"},
		"it says no":                     {&speaker{name: "far", err: no, speaks: english}, &speaker{name: "here", speaks: english}, "en-IN", "here", 0, "", "says far: no"},
		"nobody else speaks that":        {&speaker{name: "far", err: no, speaks: "ta"}, &speaker{name: "here", speaks: english}, "ta-IN", "", 0, "no", "says far: no"},
		"it is cut in the middle":        {&speaker{name: "far", err: no, cut: true, speaks: english}, &speaker{name: "here", speaks: english}, "en-IN", "f", 0, "no", ""},
		"nobody chose one":               {nil, &speaker{name: "here", speaks: english}, "en-US", "here", 0, "", ""},
		"nobody chose one for that":      {nil, &speaker{name: "here", speaks: english}, "te-IN", "", 0, "there is no voice for Telugu here", ""},
		"there is none, and none far":    {nil, nil, "en-IN", "", 0, "there is no voice for English (India) here", ""},
		"nobody knows the language":      {nil, nil, "xx-XX", "", 0, "nobody speaks xx-XX here", ""},
		"a try takes long":               {&speaker{name: "far", first: 3 * time.Second, speaks: english}, nil, "en-IN", "far", 3 * time.Second, "", ""},
		"there is none here, and it can": {&speaker{name: "far", speaks: english}, nil, "en-IN", "far", 0, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				s, told := says(c.there, c.here)
				s.once = strings.HasPrefix(name, "a try")
				sound, first, err := heard(t, s.Voice(), c.in)
				if why := fmt.Sprint(err); sound != c.want || first != c.first || err != nil && why != c.fails || err == nil && c.fails != "" {
					t.Errorf("%q after %s, %v; want %q after %s, %q", sound, first, err, c.want, c.first, c.fails)
				}
				if got := strings.Join(*told, ", "); got != c.told {
					t.Errorf("they are told %q, want %q", got, c.told)
				}
				if took := s.Took(Says); c.fails == "" && c.told == "" && took != c.first {
					t.Errorf("it took %s, want %s", took, c.first)
				}
			})
		})
	}
}

func says(there, here *speaker) (*Set, *[]string) {
	told := &[]string{}
	own := Own{}
	if here != nil {
		own.Voice = here
	}
	s := New(own, func(string) (keys.Secret, error) { return "a key", nil })
	s.Told = func(job Job, who string, err error) { *told = append(*told, fmt.Sprint(job, " ", who, ": ", err)) }
	if there != nil {
		s.says = &far[speech.Voice]{job: Says, who: there.name, by: there}
		s.in = func(language string) bool { return there.For(language) != "" }
	}
	return s, told
}

// Once one had no sound in time nobody waits for it: a voice of this computer speaks at once,
// and what is found out beside that is heard by nobody. Whoever has enough ends all of it.
func TestNobodyWaitsForAVoiceThatFailed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		there, here := &speaker{name: "far", first: time.Minute, speaks: "en"}, &speaker{name: "here", speaks: "en"}
		s, told := says(there, here)
		for i, want := range []time.Duration{2 * time.Second, 0, 0} {
			if sound, first, err := heard(t, s.Voice(), "en-IN"); sound != "here" || first != want || err != nil {
				t.Errorf("%d: %q after %s, %v", i, sound, first, err)
			}
		}
		time.Sleep(3 * time.Second)
		synctest.Wait()
		there.first = 200 * time.Millisecond
		if sound, _, _ := heard(t, s.Voice(), "en-IN"); sound != "here" {
			t.Errorf("before it is known that it speaks again it is %q", sound)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if sound, first, _ := heard(t, s.Voice(), "en-IN"); sound != "far" || first != there.first {
			t.Errorf("then it is %q after %s", sound, first)
		}
		if want := []string{"says far: far does not answer", "says far: <nil>"}; !slices.Equal(*told, want) {
			t.Errorf("they are told %q", *told)
		}
		ended := there.ended
		for range s.Voice().Say(t.Context(), "Hello.", "en-IN") { //nolint:errcheck // that is not what this is about
			break
		}
		if there.ended != ended+1 {
			t.Error("it goes on though nobody listens")
		}
	})
}

// Where nobody else speaks one that failed is asked again itself.
func TestAVoiceThatFailedIsAskedWhereNobodyElseSpeaks(t *testing.T) {
	t.Parallel()
	there := &speaker{name: "far", err: errors.New("no"), speaks: "en"}
	s, told := says(there, nil)
	if sound, _, err := heard(t, s.Voice(), "en-IN"); sound != "" || err == nil {
		t.Errorf("it says %q", sound)
	}
	there.err = nil
	if sound, _, err := heard(t, s.Voice(), "en-IN"); sound != "far" || err != nil || !slices.Equal(*told, []string{"says far: no", "says far: <nil>"}) {
		t.Errorf("then it says %q (%v), and they are told %q", sound, err, *told)
	}
}

// They choose one with its model, and a try is of that one alone.
func TestAVoiceIsChosen(t *testing.T) {
	t.Parallel()
	here := &speaker{name: "here", speaks: "en ta"}
	s := New(Own{Voice: here}, func(p string) (keys.Secret, error) {
		return map[string]keys.Secret{"elevenlabs": "k", "typesafe": "k", "known": "k"}[p], nil
	})
	if not := s.Choose(Chosen{Says: Choice{By: "sarvam"}}); not[Says] == nil || not[Hears] != nil || s.says != nil {
		t.Errorf("with no key it speaks: %v", not)
	}
	if not := s.Choose(Chosen{Says: Choice{By: "typesafe"}}); len(not) != 0 || s.says != nil {
		t.Errorf("one that has no voice speaks: %v", not)
	}
	for model, telugu := range map[string]bool{"": false, "eleven_multilingual_v2": false, "eleven_v4": true} {
		if not := s.Choose(Chosen{Says: Choice{By: "elevenlabs", Model: model}}); len(not) != 0 || s.says == nil || s.in("te-IN") != telugu || !s.in("ta-IN") {
			t.Errorf("%q: %v", model, not)
		}
	}
	for model, want := range map[string]string{"": `says by ""`, "loud": `loud by ""`, "loud x7": `loud by "x7"`} { // a voice stands after the model
		one, err := s.Once(Chosen{Says: Choice{By: "known", Model: model}, Where: map[string]string{"known": "42"}}, s.Own())
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := heard(t, one.Voice(), "en-IN"); err == nil || err.Error() != want {
			t.Errorf("%q is opened as %v, want %s", model, err, want)
		}
	}
	for by, own := range map[string]bool{"elevenlabs": false, "": true, Here: true} {
		if one, err := s.Once(Chosen{Says: Choice{By: by}}, s.Own()); err != nil || (one.own.Voice != nil) != own {
			t.Errorf("at a try of %q this computer speaks: %v (%v)", by, one.own.Voice != nil, err)
		}
	}
}

// both is a voice by a model, and that of the system beside it.
type both struct {
	*speaker
	system Voices
}

func (b both) Plain() Voices { return b.system }

// At a try they hear whom they try, and in a language that one speaks.
func TestWhoIsTried(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := New(Own{Voice: both{&speaker{name: "model", speaks: "en"}, &speaker{name: "system", speaks: "en hi"}}}, keys.Of)
		for model, want := range map[string]string{"": "system", "a/b/c.gguf": "model"} {
			one, _ := s.Once(Chosen{Says: Choice{By: Here, Model: model}}, s.Own())
			if got, _, err := heard(t, one.Voice(), "en-IN"); got != want || err != nil {
				t.Errorf("with the model %q they hear %q, %v", model, got, err)
			}
			if hi, ta := one.CanSay("hi-IN"), one.CanSay("ta-IN"); hi != (model == "") || ta {
				t.Errorf("with the model %q it can say Hindi: %v, Tamil: %v", model, hi, ta)
			}
		}
	})
}
