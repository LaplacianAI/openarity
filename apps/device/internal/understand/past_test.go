package understand

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestWhatWasBefore(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 29, 17, 0, 0, 0, time.UTC)
	const some = -1 // it was, and nobody says when
	for said, want := range map[string]time.Duration{
		"What was that error a minute ago?":          time.Minute,
		"show me what I had 20 minutes ago":          20 * time.Minute,
		"the page from half an hour ago":             30 * time.Minute,
		"what was there a couple of minutes earlier": 2 * time.Minute,
		"thirty seconds ago there was a number":      30 * time.Second,
		"what was that":                              some,
		"Go back to the page with the prices":        some,
		"I just saw a phone number":                  some,
		"what did it say earlier":                    some,
		"what was on there twenty five minutes ago":  25 * time.Minute,
		"the error from six minutes ago":             6 * time.Minute,
		"what was that 1.5 hours ago":                90 * time.Minute,
		"what was that forty-two seconds ago":        42 * time.Second,
		"what did the previous window say":           some,
		"Check the image in the previous part":       some,
		"draw it from the previous picture":          some,

		"what does this say":               0,
		"click the previous button":        0,
		"play the previous song":           0,
		"open my notes":                    0,
		"remind me in ten minutes":         0,
		"the meeting takes twenty minutes": 0,
		"make it bigger":                   0,
		"":                                 0,
	} {
		at, is := Past(said, now)
		switch {
		case want == 0 && is:
			t.Errorf("%q is about the past", said)
		case want == some && (!is || !at.IsZero()):
			t.Errorf("%q: %v, %v", said, at, is)
		case want > 0 && (!is || now.Sub(at) != want):
			t.Errorf("%q was %s ago, want %s (%v)", said, now.Sub(at), want, is)
		}
	}
}

func TestWhatTheySpeakOfIsNotWhen(t *testing.T) {
	t.Parallel()
	for said, want := range map[string]string{"the error from six minutes ago": "the error from", "five minutes ago": "", "what was that number earlier": "number"} {
		if got := Seen(said); got != want {
			t.Errorf("of %q it is %q, want %q", said, got, want)
		}
	}
}

func TestWhichTheyMean(t *testing.T) {
	t.Parallel()
	all := []string{"Builder: Export, 3 minutes ago. In it: Error, the disk is full", "Browser: Prices, 5 minutes ago. In it: Basic plan"}
	for name, c := range map[string]struct {
		m    *says
		want int
	}{
		"the second": {&says{}, 1}, "nobody is sure": {&says{}, -1}, "it fails": {&says{err: errors.New("away")}, -1},
		"it is slow": {&says{takes: time.Minute}, -1}, "it is not there": {&says{away: true}, -1},
	} {
		synctest.Test(t, func(t *testing.T) {
			_, _ = Which{c.m}.Of(t.Context(), "the prices", all)
			if c.m.likely = map[string]float64{elsewhereYet: .2}; c.m.asked > 0 {
				if n := len(c.m.q.Answers); n != 3 || c.m.q.Answers[0].Name == c.m.q.Answers[1].Name {
					t.Fatalf("%s: it may say %v", name, c.m.q.Answers)
				}
				c.m.likely[c.m.q.Answers[1].Name] = map[bool]float64{true: .8, false: .4}[c.want == 1 || c.m.err != nil || c.m.takes > 0]
			}
			at, is := Which{c.m}.Of(t.Context(), "the prices", all)
			if is != (c.want >= 0) || is && at != c.want {
				t.Errorf("%s: it is %d, %v", name, at, is)
			}
		})
	}
	if _, is := (Which{&says{}}).Of(t.Context(), "the prices", nil); is {
		t.Error("it is one of none")
	}
	if _, is := (Which{}).Of(t.Context(), "the prices", all); is {
		t.Error("with no model it is one")
	}
}
