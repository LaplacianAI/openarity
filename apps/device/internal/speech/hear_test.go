package speech

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech/pretend"
)

// ear is one that takes a while.
type ear struct {
	pretend.Voice
	takes  time.Duration
	does   func(ctx context.Context, n int, names []string) error // what goes wrong, by the number of the pass
	mu     sync.Mutex
	passes []time.Duration // how much sound each had
	names  [][]string
	// doubts is what it makes of some words, and whether it is sure. Then it is asked again.
	doubts func(words string, careful bool) (string, bool)
	again  []time.Duration // how much sound those had
}

func (e *ear) Words(ctx context.Context, sound []byte, how How) (words string, unsure bool, err error) {
	names := how.Names
	e.mu.Lock()
	e.passes, e.names = append(e.passes, lasts(len(sound))), append(e.names, names)
	n := len(e.passes)
	if how.Careful {
		e.again = append(e.again, lasts(len(sound)))
	}
	e.mu.Unlock()
	if e.does != nil {
		if err := e.does(ctx, n, names); err != nil {
			return "", false, err
		}
	}
	takes := e.takes
	if how.Careful {
		takes = 5 * takes / 2
	}
	select {
	case <-time.After(takes):
	case <-ctx.Done():
		return "", false, ctx.Err()
	}
	words = e.Hears(sound)
	if e.doubts != nil {
		words, unsure = e.doubts(words, how.Careful)
	}
	return words, unsure, nil
}

// said is what was heard, and when.
type said struct {
	Heard
	at time.Duration
}

// heard is all that comes of some sound, as from a microphone: 20 ms of it every 20 ms.
func heard(t *testing.T, e *ear, h *Hearing, sound []byte) (all []said) {
	t.Helper()
	began := time.Now()
	if h.Ear == nil {
		h.Ear = e
	}
	h.Say = func(is Heard) { all = append(all, said{is, time.Since(began)}) }
	from := make(chan []byte)
	go func() {
		defer close(from)
		for piece := range slices.Chunk(sound, 700) { // no whole frames
			time.Sleep(lasts(len(piece)))
			from <- piece
		}
	}()
	h.Hear(t.Context(), from)
	return all
}

func inTheEnd(all []said) string {
	for _, h := range all {
		if h.Done {
			return h.Words
		}
	}
	return "(never done)"
}

// What they say is known while they still say it. At a short pause it is sure, and once
// they are done all of it is there.
func TestWordsComeWhileTheyTalk(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := &ear{takes: 150 * time.Millisecond}
		all := heard(t, e, &Hearing{}, e.Says("|1000 reply to Priya |250 that Friday works for me |3000"))
		if len(all) < 5 || all[0].Words != "" || all[0].Done || all[0].at > 1200*time.Millisecond {
			t.Fatalf("it begins with %+v, want that they talk, at once", all[:min(len(all), 2)])
		}
		if first := all[1]; first.Words == "" || first.at > 1800*time.Millisecond {
			t.Errorf("the first words are %+v, want them within a second", first)
		}
		if e.passes[0] > 700*time.Millisecond {
			t.Errorf("the first pass has %s of sound: what was before they talked is not for the ear", e.passes[0])
		}
		pause := slices.IndexFunc(all, func(h said) bool { return h.Pause })
		if h := all[pause]; h.Words != "reply to Priya" || h.Sure != h.Words || h.at > 2050*time.Millisecond+200*time.Millisecond {
			t.Errorf("at the short pause it is %+v", h)
		}
		last := all[len(all)-1]
		if ends := 1000 + 250 + 8*260; !last.Done || last.Words != "reply to Priya that Friday works for me" || last.Sure != last.Words || last.at > time.Duration(ends+900)*time.Millisecond {
			t.Errorf("in the end it is %+v", last)
		}
		for i, h := range all[:len(all)-1] {
			if h.Done || !strings.HasPrefix(h.Words, h.Sure) || !strings.HasPrefix(last.Words, h.Sure) {
				t.Errorf("%d: %+v", i, h)
			}
		}
	})
}

// One word alone is sure at the pause after it, though it was heard once.
func TestAWordAlone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := &ear{takes: 100 * time.Millisecond}
		all := heard(t, e, &Hearing{}, e.Says("|1000 stop |2000"))
		if at := slices.IndexFunc(all, func(h said) bool { return h.Pause }); at < 0 || all[at].Words != "stop" || all[at].Sure != "stop" {
			t.Errorf("heard %+v, want “stop”, and that it is sure", all)
		}
	})
}

// They went on while the ear was at it. That is no pause any more.
func TestABreathIsNoPause(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := &ear{takes: 80 * time.Millisecond}
		for _, h := range heard(t, e, &Hearing{}, e.Says("|1000 one |120 two |120 three |120 four |120 five |120 six |120 seven |120 eight |3000")) {
			if h.Pause && !strings.HasSuffix(h.Words, "eight") {
				t.Errorf("a pause at %+v", h)
			}
		}
	})
}

// While nobody talks no ear is given anything, however loud it is there.
func TestNobodyTalksAndNothingIsHeard(t *testing.T) {
	t.Parallel()
	room := func(high int) []byte { return pretend.Sound(6*time.Second, high) }
	keys := []byte{}
	for range 30 { // one a third of a second: 40 ms of a loud click
		keys = append(append(keys, pretend.Sound(40*time.Millisecond, 9000)...), pretend.Sound(290*time.Millisecond, pretend.Hush)...)
	}
	for name, sound := range map[string][]byte{"an empty room": room(pretend.Hush), "a fan": room(2500), "someone types": keys, "nothing at all": room(0)} {
		synctest.Test(t, func(t *testing.T) {
			e := &ear{}
			if all := heard(t, e, &Hearing{}, sound); len(all) != 0 || len(e.passes) != 0 {
				t.Errorf("%s: heard %+v in %d passes", name, all, len(e.passes))
			}
		})
	}
}

// They talk beside a fan, and after a door that slams.
func TestTheyAreHeardInALoudRoom(t *testing.T) {
	t.Parallel()
	for name, before := range map[string][]byte{"a fan": pretend.Sound(3*time.Second, 600), "a door": append(append(pretend.Sound(time.Second, pretend.Hush), pretend.Sound(120*time.Millisecond, 30000)...), pretend.Sound(200*time.Millisecond, pretend.Hush)...)} {
		synctest.Test(t, func(t *testing.T) {
			e := &ear{takes: 100 * time.Millisecond}
			high := pretend.Hush
			if name == "a fan" {
				high = 600
			}
			sound := append(append(before, e.Says("open the second one and read it to me")...), pretend.Sound(3*time.Second, high)...)
			if got := inTheEnd(heard(t, e, &Hearing{}, sound)); got != "open the second one and read it to me" {
				t.Errorf("%s: heard %q", name, got)
			}
		})
	}
}

// Somebody talks softly, or far from the microphone. Each word here is a hum that is fifteen
// times as loud, so this is the same sound, only less of it.
func TestASoftVoiceIsHeard(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		quiet := func(sound []byte) []byte {
			out := make([]byte, len(sound))
			for i := 0; i+1 < len(sound); i += 2 {
				binary.LittleEndian.PutUint16(out[i:], uint16(int16(binary.LittleEndian.Uint16(sound[i:]))/12))
			}
			return out
		}
		began := 0
		h := &Hearing{Ear: &ear{}, Say: func(is Heard) {
			if is.Words == "" && !is.Done {
				began++
			}
		}}
		from := make(chan []byte)
		var v pretend.Voice
		go func() {
			defer close(from)
			from <- quiet(v.Says("|1000 reply to Priya that Friday works |2000"))
		}()
		if h.Hear(t.Context(), from); began != 1 {
			t.Errorf("they were heard to talk %d times, want once", began)
		}
	})
}

// How long a silence is before they are done goes by what they said, and by how they pause.
func TestTheyAreDoneWhenTheyAre(t *testing.T) {
	t.Parallel()
	for script, c := range map[string]struct {
		least, most time.Duration
	}{
		"scroll down":         {300 * time.Millisecond, 420 * time.Millisecond},
		"open the second one": {500 * time.Millisecond, 700 * time.Millisecond},
		"tell Priya that":     {2400 * time.Millisecond, 2700 * time.Millisecond}, // there is more to come
		"open the page with":  {2400 * time.Millisecond, 2700 * time.Millisecond},
		"open the mail,":      {2400 * time.Millisecond, 2700 * time.Millisecond}, // as an ear marks it
		"look up when |200 the last train |200 to Madurai leaves |200 on Friday and |200 tell me which |200 of them has |200 a seat left": {1300 * time.Millisecond, 1700 * time.Millisecond}, // who says much stops to think
		"one |500 two |520 three |510 four |500 five |510 six":                                                                            {650 * time.Millisecond, 1200 * time.Millisecond},  // who pauses for so long
	} {
		synctest.Test(t, func(t *testing.T) {
			e := &ear{takes: 60 * time.Millisecond}
			said := e.Says(script)
			all := heard(t, e, &Hearing{}, append(append(pretend.Sound(time.Second, pretend.Hush), said...), pretend.Sound(4*time.Second, pretend.Hush)...))
			last := all[len(all)-1]
			if after := last.at - time.Second - lasts(len(said)); !last.Done || after < c.least || after > c.most {
				t.Errorf("%q: they are done %s after their last word (%+v), want between %s and %s", script, after, last, c.least, c.most)
			}
		})
	}
}

// An ear takes half a minute of sound at most. Who talks for longer is heard all the same,
// each word once, with pauses and without.
func TestTheyTalkForLong(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		every int // so many words a pause
		most  time.Duration
	}{"with pauses": {9, 19 * time.Second}, "without any": {1000, 26 * time.Second}} {
		every := c.every
		synctest.Test(t, func(t *testing.T) {
			e := &ear{takes: 300 * time.Millisecond}
			var script, want []string
			for i := range 300 {
				w := fmt.Sprintf("w%d", i)
				script, want = append(script, w), append(want, w)
				if i%every == every-1 {
					script = append(script, "|350")
				} else if every == 1000 {
					script = append(script, "|40") // as between any two words
				}
			}
			got := strings.Fields(inTheEnd(heard(t, e, &Hearing{}, e.Says("|1000 "+strings.Join(script, " ")+" |3000"))))
			if !slices.Equal(got, want) {
				at := 0
				for at < min(len(got), len(want)) && got[at] == want[at] {
					at++
				}
				t.Errorf("%s: %d words, want %d. From %d on it is %q", name, len(got), len(want), at, got[at:min(len(got), at+5)])
			}
			if most := slices.Max(e.passes); most > c.most {
				t.Errorf("%s: a pass had %s of sound, want %s at most", name, most, c.most)
			}
		})
	}
}

// They begin again while the last words are still on their way. Those come first.
func TestOneComesAfterTheOther(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := &ear{takes: 700 * time.Millisecond}
		all := heard(t, e, &Hearing{}, e.Says("|1000 scroll down |700 what is new |3000"))
		var got []string
		talks := false
		for _, h := range all {
			if begins := h.Words == "" && !h.Done; begins == talks {
				t.Errorf("%+v, though it is known already that they talk: %v", h, talks)
			}
			if talks = !h.Done; h.Done {
				got = append(got, h.Words)
			}
		}
		if want := []string{"scroll down", "what is new"}; !slices.Equal(got, want) {
			t.Errorf("heard %q, want %q", got, want)
		}
	})
}

// What is on their screen is told to the ear. Some then say that over and over: those go on
// without.
func TestTheEarIsToldNames(t *testing.T) {
	t.Parallel()
	names := []string{"Priya Nair", "Quarterly numbers"}
	for name, c := range map[string]struct {
		does func(ctx context.Context, n int, names []string) error
		with int // passes that were told them, at least
	}{
		"all is well": {nil, 3},
		"it never ends": {func(ctx context.Context, _ int, names []string) error {
			if len(names) == 0 {
				return nil
			}
			<-ctx.Done()
			return ctx.Err()
		}, 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			e := &ear{takes: 100 * time.Millisecond, does: c.does}
			h := &Hearing{Names: func(context.Context) []string { time.Sleep(300 * time.Millisecond); return names }}
			all := heard(t, e, h, e.Says("|1000 write to Priya about the quarterly numbers and the plan for Friday |4000"))
			if got := inTheEnd(all); got != "write to Priya about the quarterly numbers and the plan for Friday" {
				t.Errorf("%s: heard %q", name, got)
			}
			told := 0
			for _, n := range e.names {
				if slices.Equal(n, names) {
					told++
				}
			}
			if last := all[len(all)-1]; last.at > 9*time.Second {
				t.Errorf("%s: that was known after %s", name, last.at)
			}
			if len(e.names[0]) != 0 || told < c.with || c.does != nil && told > 1 {
				t.Errorf("%s: it was told %d times of %d, want %d or more, and nothing before they are known", name, told, len(e.names), c.with)
			}
		})
	}
}

// The ear fails. What was heard before that stands, and it is said why there is no more.
func TestAnEarThatFails(t *testing.T) {
	t.Parallel()
	away := errors.New("no such ear")
	for name, c := range map[string]struct {
		from int // the first pass that fails
		want string
	}{"at once": {1, ""}, "on the way": {4, "open the"}} {
		synctest.Test(t, func(t *testing.T) {
			e := &ear{takes: 100 * time.Millisecond, does: func(_ context.Context, n int, _ []string) error {
				if n >= c.from {
					return away
				}
				return nil
			}}
			all := heard(t, e, &Hearing{}, e.Says("|1000 open the second one and read it to me |4000"))
			last := all[len(all)-1]
			if !last.Done || !errors.Is(last.Failed, away) || !strings.HasPrefix(last.Words, c.want) || c.want == "" && last.Words != "" {
				t.Errorf("%s: in the end it is %+v", name, last)
			}
			if n := len(e.passes); n > 25 {
				t.Errorf("%s: it was asked %d times", name, n)
			}
		})
	}
	synctest.Test(t, func(t *testing.T) { // once only
		e := &ear{takes: 100 * time.Millisecond}
		e.does = func(_ context.Context, n int, _ []string) error {
			if n == 5 {
				return away
			}
			return nil
		}
		all := heard(t, e, &Hearing{}, e.Says("|1000 open the second one and read it to me |4000"))
		if last := all[len(all)-1]; last.Failed != nil || last.Words != "open the second one and read it to me" {
			t.Errorf("in the end it is %+v", last)
		}
	})
}

// The ear fails for a while as they talk on. That is no noise in the room: all they said is
// heard once it is back. Where it never is they are told, and not after it was asked for ever.
func TestAnEarThatFailsAsTheyTalkOn(t *testing.T) {
	t.Parallel()
	away := errors.New("no such ear")
	line := strings.Repeat("one two three four five six |200 ", 7) // twelve seconds
	for name, c := range map[string]struct {
		fails time.Duration // from the first pass on
		line  string
		want  string
	}{
		"for six seconds":                  {6 * time.Second, line, strings.TrimSpace(strings.ReplaceAll(line, "|200 ", ""))},
		"for ever":                         {time.Hour, line, ""},
		"for ever, and they talk for long": {time.Hour, strings.Repeat(line, 4), ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var first time.Time
				e := &ear{takes: 100 * time.Millisecond}
				e.does = func(context.Context, int, []string) error {
					if first.IsZero() {
						first = time.Now()
					}
					if time.Since(first) < c.fails {
						return away
					}
					return nil
				}
				all := heard(t, e, &Hearing{}, e.Says("|1000 "+c.line+" |4000"))
				done := all[slices.IndexFunc(all, func(h said) bool { return h.Done })]
				if done.Words != c.want || errors.Is(done.Failed, away) != (c.want == "") {
					t.Errorf("in the end it is %+v, want %q", done, c.want)
				}
				if n := len(e.passes); n > 400 {
					t.Errorf("it was asked %d times", n)
				}
			})
		})
	}
}

// Where it is not sure of what they said it takes a second look, with more care. That is
// waited for, and nobody begins on the first. Of what it is sure of there is none.
func TestWhatItIsNotSureOfIsLookedAtAgain(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		script string
		doubts func(words string, careful bool) (string, bool)
		again  int
		want   string
		unsure bool
		most   time.Duration // after the last word
	}{
		"it is sure": {"|1000 who wrote to me |3000", nil, 0, "who wrote to me", false, 800 * time.Millisecond},
		"with care it hears better": {"|1000 who wrote to me |3000", func(words string, careful bool) (string, bool) {
			if careful {
				return words, false
			}
			return strings.ReplaceAll(words, "who wrote", "Pooro"), true
		}, 1, "who wrote to me", false, 1100 * time.Millisecond},
		"it stays unsure":    {"|1000 who wrote to me |3000", func(words string, _ bool) (string, bool) { return words, true }, 1, "who wrote to me", true, 1100 * time.Millisecond},
		"once in each pause": {"|1000 open the mail |900 from Priya |3000", func(words string, careful bool) (string, bool) { return words, !careful }, 2, "open the mail from Priya", false, 1100 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				e := &ear{takes: 200 * time.Millisecond, doubts: c.doubts}
				h := &Hearing{}
				for range knows { // so that this pause is none that ends it
					h.pauses.add(700 * time.Millisecond)
				}
				sound := e.Says(c.script)
				all := heard(t, e, h, sound)
				last := all[len(all)-1]
				if !last.Done || last.Words != c.want || last.Unsure != c.unsure || last.Failed != nil {
					t.Errorf("in the end it is %+v", last)
				}
				if after := last.at - (lasts(len(sound)) - 3*time.Second); after > c.most+400*time.Millisecond {
					t.Errorf("that is %s after their last word", after)
				}
				if len(e.again) != c.again {
					t.Errorf("it looked with care %d times, want %d", len(e.again), c.again)
				}
				for _, h := range all[:len(all)-1] {
					if h.Pause && h.Sure != "" && !strings.HasPrefix(c.want, h.Sure) {
						t.Errorf("it is sure of %q", h.Sure)
					}
				}
			})
		})
	}
}

// They go on while it takes its second look. What they add is heard as ever.
func TestTheyGoOnMeanwhile(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := &ear{takes: 200 * time.Millisecond, doubts: func(words string, careful bool) (string, bool) { return words, !careful }}
		if got := inTheEnd(heard(t, e, &Hearing{}, e.Says("|1000 open the mail |400 from Priya and read it to me |3000"))); got != "open the mail from Priya and read it to me" {
			t.Errorf("heard %q", got)
		}
	})
}

// An ear is slower than anyone could know: this computer is busy, or an old one. It is heard
// what they said all the same, and what they say next without such a wait. Once it is quick
// again one that is stuck is given up as soon as ever.
func TestASlowEarIsWaitedFor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e, h := &ear{takes: 3 * time.Second}, &Hearing{}
		for i, most := range []time.Duration{14 * time.Second, 9 * time.Second} {
			sound := e.Says("|1000 reply to Priya that Friday works |1000")
			all := heard(t, e, h, append(sound, pretend.Sound(20*time.Second, pretend.Hush)...))
			last := all[len(all)-1]
			if !last.Done || last.Words != "reply to Priya that Friday works" || last.Failed != nil {
				t.Errorf("%d: in the end it is %+v", i, last)
			}
			if after := last.at - lasts(len(sound)) + time.Second; after > most {
				t.Errorf("%d: that is %s after their last word, want %s at most", i, after, most)
			}
		}
		e.takes = 100 * time.Millisecond
		for range keeps { // it is known by now how quick it is
			h.passes.add(e.takes)
		}
		if heard(t, e, h, e.Says("|1000 next tab |2000")); h.patience != 0 {
			t.Errorf("it is as patient as before: %d", h.patience)
		}
	})
}

// A second look that fails, or takes too long, leaves what was heard at the first: they are
// not told that nothing was.
func TestASecondLookThatFails(t *testing.T) {
	t.Parallel()
	for name, fails := range map[string]func(ctx context.Context) error{
		"it fails": func(context.Context) error { return errors.New("no such ear") },
		"it takes too long": func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				e := &ear{takes: 100 * time.Millisecond, doubts: func(words string, _ bool) (string, bool) { return words, true }}
				e.does = func(ctx context.Context, _ int, _ []string) error {
					if len(e.again) > 0 {
						return fails(ctx)
					}
					return nil
				}
				all := heard(t, e, &Hearing{}, e.Says("|1000 open the mail |3000"))
				if last := all[len(all)-1]; last.Words != "open the mail" || !last.Unsure || last.Failed != nil || len(e.again) != 1 {
					t.Errorf("in the end it is %+v, after %d looks with care", last, len(e.again))
				}
			})
		})
	}
}

// They say it, and mute it right after. So it was said.
func TestTheyMuteOnceTheySaidIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := &ear{takes: 200 * time.Millisecond}
		sound := e.Says("|1000 reply to Priya that Friday works |120")
		all := heard(t, e, &Hearing{}, sound)
		if last := all[len(all)-1]; !last.Done || last.Words != "reply to Priya that Friday works" || last.Failed != nil || last.at > lasts(len(sound))+500*time.Millisecond {
			t.Errorf("in the end it is %+v, want all of it, soon after %s", last, lasts(len(sound)))
		}
	})
}

// They mute in the middle of a word. Nothing is made of what they began to say, and nothing
// comes after that.
func TestTheyMuteWhileTheyTalk(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := &ear{takes: 400 * time.Millisecond}
		all := heard(t, e, &Hearing{}, e.Says("|1000 this is not for you at"))
		last := all[len(all)-1]
		if !last.Done || last.Words != "" || last.Failed != nil {
			t.Errorf("in the end it is %+v, want nothing", last)
		}
		n := len(all)
		time.Sleep(time.Minute)
		if len(all) != n {
			t.Errorf("then came %+v", all[n:])
		}
	})
}

// far is an ear that is somewhere else.
type far struct{ *ear }

func (far) Far() bool { return true }

// One that is somewhere else is asked at their pauses alone, each time by a request of its
// own. It takes long, so what they said before a pause counts though they went on by then,
// and nobody waits for the answer to a question that is no longer the one.
func TestAnEarThatIsSomewhereElse(t *testing.T) {
	t.Parallel()
	const begins, word = 1000, 260 // ms
	for name, c := range map[string]struct {
		script string
		takes  time.Duration
		pauses []string        // what they said before each
		passes []time.Duration // how much sound was given each time, about
		done   time.Duration   // after it began, about
	}{
		"no question while they talk":     {"|1000 open the second one and read it |3000", 300 * time.Millisecond, []string{"open the second one and read it"}, []time.Duration{2150}, begins + 7*word + 600},
		"they went on after a pause":      {"|1000 reply to Priya |300 that Friday works for me |3000", 600 * time.Millisecond, []string{"reply to Priya", "reply to Priya that Friday works for me"}, []time.Duration{1200, 2800}, begins + 8*word + 300 + 80 + 600},
		"a gap between two words is none": {"|1000 reply |120 now |3000", 600 * time.Millisecond, []string{"reply now"}, []time.Duration{680, 1000}, begins + 2*word + 120 + 80 + 600},
		"they paused anew meanwhile":      {"|1000 reply |300 now |3000", 900 * time.Millisecond, []string{"reply now"}, []time.Duration{680, 1400}, begins + 2*word + 300 + 250 + 900},
		"another one steps in for it":     {"|1000 open the mail |9000", 3200 * time.Millisecond, []string{"open the mail"}, []time.Duration{1200}, begins + 3*word + 80 + 3200},
		"it is slow, and they hesitate":   {"|1000 reply to Priya |300 that |120 Friday works for me |3000", 1200 * time.Millisecond, []string{"reply to Priya", "reply to Priya that Friday works for me"}, []time.Duration{1200, 2900}, begins + 8*word + 420 + 80 + 1200},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				e := &ear{takes: c.takes, doubts: func(w string, _ bool) (string, bool) { return w, true }}
				all := heard(t, e, &Hearing{Ear: far{e}, Names: func(context.Context) []string { return []string{"Priya"} }}, e.Says(c.script))
				var pauses []string
				for _, h := range all {
					if h.Pause {
						pauses = append(pauses, h.Words)
					}
				}
				last := all[len(all)-1]
				if want := c.pauses[len(c.pauses)-1]; !slices.Equal(pauses, c.pauses) || !last.Done || last.Words != want || last.Failed != nil || !last.Unsure {
					t.Errorf("at pauses it heard %q, and in the end %+v, want %q", pauses, last, c.pauses)
				}
				near := func(got, want, by time.Duration) bool { return got > want-by && got < want+by }
				if want := c.done * time.Millisecond; !near(last.at, want, 90*time.Millisecond) {
					t.Errorf("all of it is known after %s, want %s", last.at, want)
				}
				for i, names := range e.names {
					if !slices.Equal(names, []string{"Priya"}) {
						t.Errorf("the %d. time it is told %q", i+1, names)
					}
				}
				if len(e.passes) != len(c.passes) || len(e.again) != 0 {
					t.Fatalf("it was asked with %v, and again with %v, want %v", e.passes, e.again, c.passes)
				}
				for i, got := range e.passes {
					if want := c.passes[i] * time.Millisecond; !near(got, want, 160*time.Millisecond) {
						t.Errorf("the %d. time it had %s of sound, want %s", i+1, got, want)
					}
				}
			})
		})
	}
}

// A fan goes on, or music, and nobody says anything. Before long that is only the room, or
// nobody could be asked anything. What they say beside it is heard.
func TestANoiseThatGoesOnIsTheRoom(t *testing.T) {
	t.Parallel()
	music := func(d time.Duration) (b []byte) { // now loud and now soft
		for i := range int(d / (100 * time.Millisecond)) {
			b = append(b, pretend.Sound(100*time.Millisecond, 500+500*(i%3))...)
		}
		return b
	}
	for name, c := range map[string]struct {
		noise func(time.Duration) []byte
		most  time.Duration // until it is only the room
		talks int           // at most, in a minute
	}{
		"a fan": {func(d time.Duration) []byte { return pretend.Sound(d, 500) }, 4 * time.Second, 1},
		"music": {music, 7 * time.Second, 12},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				e := &ear{takes: 100 * time.Millisecond}
				all := heard(t, e, &Hearing{}, slices.Concat(pretend.Sound(time.Second, pretend.Hush), c.noise(time.Minute)))
				talks, longest, began := 0, time.Duration(0), time.Duration(0)
				for _, h := range all {
					if h.Words != "" {
						t.Errorf("heard %+v in it", h)
					}
					if h.Done {
						longest = max(longest, h.at-began)
					} else {
						began, talks = h.at, talks+1
					}
				}
				if talks == 0 || talks > c.talks || longest > c.most {
					t.Errorf("somebody talked %d times, up to %s, want %d and %s at most", talks, longest, c.talks, c.most)
				}
			})
			synctest.Test(t, func(t *testing.T) { // it began while they talked for long
				e := &ear{takes: 100 * time.Millisecond}
				line := e.Says("|1000 " + strings.Repeat("one two three four five six |200 ", 11) + "that is all")
				all := heard(t, e, &Hearing{}, slices.Concat(line, c.noise(time.Minute)))
				done := all[slices.IndexFunc(all, func(h said) bool { return h.Done })]
				if ends := lasts(len(line)); !strings.HasSuffix(done.Words, "that is all") || done.at-ends > 32*time.Second {
					t.Errorf("after a long line it is done with %q, %s after that", done.Words, done.at-ends)
				}
			})
			synctest.Test(t, func(t *testing.T) {
				e := &ear{takes: 100 * time.Millisecond}
				said := e.Says("open the mail")
				if got := inTheEnd(heard(t, e, &Hearing{}, slices.Concat(pretend.Sound(time.Second, pretend.Hush), pretend.Sound(8*time.Second, 300), said, pretend.Sound(3*time.Second, 300)))[2:]); got != "open the mail" {
					t.Errorf("beside it they are heard to say %q", got)
				}
			})
		})
	}
}

// An ear is stuck. Each time they are told so within ten seconds of their last word, and
// whoever asks them something waits no longer than that.
func TestAnEarThatIsStuck(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e, h := &ear{takes: time.Hour}, &Hearing{}
		for i := range 4 {
			sound := e.Says("|1000 reply to Priya that Friday works |1000")
			all := heard(t, e, h, append(sound, pretend.Sound(30*time.Second, pretend.Hush)...))
			last := all[len(all)-1]
			if after := last.at - lasts(len(sound)) + time.Second; !last.Done || last.Failed == nil || after > stuck+time.Second {
				t.Errorf("%d: it is %+v, %s after their last word", i, last, after)
			}
		}
	})
}

// A hiccup now and then does not add up: a look in the usual time has the next one wait no
// longer than that. One that fails at once says nothing of how quick an ear is.
func TestHowPatientItIs(t *testing.T) {
	t.Parallel()
	h, p, no := &Hearing{}, pass{sound: make([]byte, 2*second)}, errors.New("no")
	usual := h.usual(p)
	for i, c := range []struct {
		took time.Duration
		late bool
		err  error
		want int
	}{
		{usual, true, no, 1},
		{usual * 2, true, no, 2},
		{0, false, no, 2},
		{usual * 3, false, nil, 2},
		{usual * 9 / 10, false, nil, 0},
		{usual, true, no, 1},
		{usual, true, no, 2},
		{usual, true, no, 3},
		{usual, true, no, 3},
		{usual / 9, false, nil, 0},
	} {
		if h.took(p, c.took, c.late, c.err); h.patience != c.want {
			t.Errorf("%d: it is %d, want %d", i, h.patience, c.want)
		}
	}
	h.patience = patient
	if late := h.late(p); late != stuck {
		t.Errorf("it waits %s at most, want %s", late, stuck)
	}
}
