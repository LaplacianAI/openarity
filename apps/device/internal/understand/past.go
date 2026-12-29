package understand

import (
	"cmp"
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

var (
	// ago is how long back something was, as people say it.
	ago = regexp.MustCompile(`(?i)\b(\d+|an?|one|two|three|four|five|ten|fifteen|twenty|thirty|half an|a few|a couple(?: of)?|some) (seconds?|minutes?|mins?|hours?) (?:ago|back|earlier|before)\b`)
	// before is that it was, and not when.
	before = regexp.MustCompile(`(?i)\b(?:just now|a (?:moment|while|bit) ago|earlier|previous(?:ly)?|(?:go|going) back to|i (?:just )?(?:saw|had|was (?:at|on|in|looking at|reading))|(?:what|which) was (?:that|it|the)|where was (?:that|it|the))\b`)

	many = map[string]int{"a": 1, "an": 1, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "ten": 10, "fifteen": 15, "twenty": 20, "thirty": 30, "a few": 3, "a couple": 2, "a couple of": 2, "some": 5}
)

// Past is whether something they said is about what was on their screen before, and when that was.
// at is none where they do not say. What they ask for later is none of it.
func Past(said string, now time.Time) (at time.Time, is bool) {
	plain := words.Plain(said)
	if m := ago.FindStringSubmatch(plain); m != nil {
		each := time.Minute
		switch unit := strings.ToLower(m[2]); {
		case strings.HasPrefix(unit, "sec"):
			each = time.Second
		case strings.HasPrefix(unit, "hour"):
			each = time.Hour
		}
		if strings.EqualFold(m[1], "half an") {
			return now.Add(-each / 2), true
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			n = many[strings.ToLower(m[1])]
		}
		return now.Add(-time.Duration(n) * each), true
	}
	return time.Time{}, before.MatchString(plain)
}

// Which is the one of some things that they mean, by its number, or none where nobody is sure.
type Which struct{ Model Model }

// Of tells it by what each is, as somebody would say it.
func (w Which) Of(ctx context.Context, said string, all []string) (at int, is bool) {
	if w.Model == nil || len(all) == 0 {
		return 0, false
	}
	if c, is := w.Model.(comes); is && !c.There() {
		return 0, false
	}
	ctx, done := context.WithTimeout(ctx, placeIn)
	defer done()
	q := Question{Text: "Which of these was on their screen as they saw what they speak of?"}
	for i, one := range all {
		name := cmp.Or(strings.Join(words.Telling(one), " "), one)
		if len(name) > 40 {
			name = name[:strings.LastIndex(name[:41], " ")+1]
		}
		q.Answers = append(q.Answers, Fact{strings.TrimSpace(name + " " + strconv.Itoa(i+1)), one})
	}
	q.Answers = append(q.Answers, Fact{elsewhereYet, "none of these"})
	likely, err := w.Model.Ask(ctx, Facts{{"they say", said}}, q)
	if err != nil {
		return 0, false
	}
	for i := range all {
		if likely[q.Answers[i].Name] >= goesTo {
			return i, true
		}
	}
	return 0, false
}
