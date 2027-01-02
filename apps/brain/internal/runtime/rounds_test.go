package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// A run that looks and does nothing, or does again what changed nothing, is told so, and comes to an
// end: in one of them nothing happened for two minutes, until its person stopped it.
func TestARunThatGoesRoundComesToAnEnd(t *testing.T) {
	t.Parallel()
	const pic, scroll, press, wait = `{"steps":[],"picture":true}`, `{"steps":["scroll down"],"picture":true}`, `{"steps":["press 1"],"picture":true}`, `{"steps":[]}`
	still, moved := "Scrolled"+unchanged, "Scrolled"
	type turn struct{ args, done, problem string }
	nothing, same, other := turn{args: pic}, turn{scroll, still, ""}, turn{press, "Pressed “A”" + unchanged, ""}
	grey, gone := turn{scroll, "", "“A” is greyed out"}, turn{scroll, "", "“A” is gone"}
	none := turn{wait, "Waited for something new, and " + nothingCame + ". Do a step, or tell the person what you see", ""}
	third, fourth, fifth := turn{`{"steps":["press 2"],"picture":true}`, still, ""}, turn{`{"steps":["press 3"],"picture":true}`, still, ""}, turn{`{"steps":["press 4"],"picture":true}`, still, ""}
	// A step with no picture, and a look for one after it.
	blindly, sees := turn{`{"steps":["press 1"]}`, still, ""}, turn{args: pic}
	for name, c := range map[string]struct {
		turns []turn
		ends  int  // at which of them, 0 for none
		again int  // how many of them are told that it did the same before
		blind bool // whether no picture ever comes
	}{
		"only looks":               {[]turn{nothing, nothing, nothing, nothing, nothing}, 4, 0, false},
		"does the same":            {[]turn{same, same, same, same, same}, 5, 3, false},
		"both":                     {[]turn{nothing, nothing, same, nothing, nothing, same, same}, 7, 1, false},
		"two take turns":           {[]turn{same, other, same, other, same, other}, 6, 3, false},
		"three take turns":         {[]turn{same, other, grey, same, other, grey, same}, 7, 3, false},
		"something else each time": {[]turn{same, other, grey, gone, third, fourth, fifth}, 0, 0, false},
		"four take turns":          {[]turn{same, other, third, fourth, same, other, third, fourth}, 0, 0, false},
		"a picture in between":     {[]turn{blindly, sees, blindly, sees, blindly, sees, blindly, sees, blindly}, 9, 3, false},
		"it changes something":     {[]turn{{scroll, moved, ""}, {scroll, moved, ""}, {scroll, moved, ""}, {scroll, moved, ""}, {scroll, moved, ""}}, 0, 0, false},
		"then changes something":   {[]turn{same, same, same, {scroll, moved, ""}, same, same, same}, 0, 4, false},
		"it waits between":         {[]turn{nothing, nothing, {args: wait}, nothing, nothing, nothing}, 0, 0, false},
		"they spoke between":       {[]turn{nothing, nothing, {pic, "", "They said something"}, nothing, nothing, nothing}, 0, 0, false},
		"it is stopped every time": {[]turn{grey, grey, grey, grey, grey}, 5, 3, false},
		"stopped in turns":         {[]turn{grey, gone, grey, gone, grey, gone}, 6, 3, false},
		"nothing only later":       {[]turn{{scroll, moved, ""}, same, same, same, same}, 0, 3, false},
		"it waits for a reply":     {[]turn{same, none, same, none, same, none, same, none, same}, 9, 3, false},
		"and one comes":            {[]turn{same, none, same, {wait, "Waited, and something is new", ""}, same, same, same}, 0, 3, false},
		"no picture ever comes":    {[]turn{nothing, nothing, nothing, nothing, nothing, nothing}, 5, 0, true},
		"it comes to do something": {[]turn{nothing, nothing, {press, "Pressed “A”", ""}, nothing, nothing, nothing}, 0, 0, true},
	} {
		says := &sayings{state: func(time.Duration) (db.LookStateRow, error) { return db.LookStateRow{State: db.LookAnswered}, nil }}
		c2 := aComputer(says)
		c2.pictured, c2.every = !c.blind, time.Millisecond
		ends, again, asks := 0, 0, 0
		for i, turn := range c.turns {
			c2.end = func(text string) bool {
				if asks++; ends == 0 {
					ends = i + 1
				}
				if !strings.Contains(text, "Stop calling tools and answer now") || strings.Contains(text, "%") {
					t.Errorf("%s: it is asked to end with %q", name, text)
				}
				return asks == 1
			}
			row := db.TakeLooksRow{ID: uuid.New(), Shows: true, Pictured: !c.blind && strings.Contains(turn.args, `"picture":true`), Problem: turn.problem}
			if turn.done != "" {
				row.Done = []string{turn.done}
			}
			says.unread = []db.TakeLooksRow{row}
			got, err := c2.tool(func(context.Context, devicePayload) error { return nil }).Result(t.Context(), json.RawMessage(turn.args))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(got.Output, sameAgain) {
				again++
			}
			if !strings.HasSuffix(got.Output, windowFollows) {
				t.Errorf("%s: it is told %q, and the window comes after that", name, got.Output)
			}
		}
		if ends != c.ends || again != c.again {
			t.Errorf("%s: it ends at %d and is told %d times, want %d and %d", name, ends, again, c.ends, c.again)
		}
	}
	// One that cannot be asked to end is told all the same.
	c := aComputer(&sayings{})
	for range roundsEnd + 1 {
		c.round(true, nil, "")
	}
	if c.rounds.row != roundsEnd+1 {
		t.Errorf("after %d rounds it counts %d", roundsEnd+1, c.rounds.row)
	}
}

// A run that waits comes to an end: where nothing comes, and where a clock on the screen changes it all the
// time. In four days of real runs two waited 24 and 25 times in a row.
func TestARunThatWaitsComesToAnEnd(t *testing.T) {
	t.Parallel()
	type turn struct {
		args string
		done []string
		but  string // the problem
		fast bool   // whether it is a fast model's
	}
	const wait = `{"steps":[]}`
	nothing := "Waited for something new, and " + nothingCame + ". Do a step, or tell the person what you see"
	none, news := turn{args: wait, done: []string{nothing}}, turn{args: wait}
	step, stopped := turn{args: `{"steps":["press 1"]}`, done: []string{"Pressed “A”"}}, turn{args: wait, but: "They still talk"}
	wrote := turn{args: wait, done: []string{"Pressed “A”"}} // the step stood in its words
	seen, back := turn{args: `{"steps":[],"picture":true}`}, turn{args: `{"steps":[],"at":["22:08:21.4"]}`}
	// seven is as long as it may wait while something changes, before and after a turn.
	seven := func(between turn) []turn {
		some := slices.Repeat([]turn{news}, waitsMost-1)
		return slices.Concat(some, []turn{between}, some)
	}
	for name, c := range map[string]struct {
		turns []turn
		ends  int  // at which of them it is asked to end, 0 for none
		told  int  // how many of them are answered by it
		over  bool // whether it was asked to end before, for another reason
		words bool // whether they said something that it has next
		mute  error
	}{
		"nothing comes":                 {turns: []turn{none, none, none, none, none}, ends: 3, told: 2},
		"two looks of it in one answer": {turns: []turn{none, none, {args: wait, done: []string{nothing, nothing}}}, ends: 3},
		"a clock on the screen":         {turns: slices.Repeat([]turn{news}, waitsMost+1), ends: 8, told: 1},
		"now and then":                  {turns: []turn{none, none, news, none, none, news, none, none, news}, ends: 8, told: 1},
		"it comes in time":              {turns: []turn{none, none, news, step}},
		"a step between":                {turns: seven(step)},
		"a step in its words":           {turns: seven(wrote)},
		"they talked between":           {turns: seven(stopped)},
		"a picture between":             {turns: seven(seen)[:waitsMost+1], ends: 9},
		"it looked back between":        {turns: seven(back)[:waitsMost+1], ends: 9},
		"a fast model looks":            {turns: slices.Repeat([]turn{{args: wait, fast: true}}, 2*waitsMost)},
		"it was to end already":         {turns: []turn{none, none, none, none}, ends: 3, told: 2, over: true},
		"they said something":           {turns: []turn{none, none, none, none, none, none}, words: true},
		"nobody knows if they did":      {turns: []turn{none, none, none, none, none, none}, mute: errors.New("gone")},
	} {
		says := &sayings{words: c.words, mute: c.mute, state: func(time.Duration) (db.LookStateRow, error) { return db.LookStateRow{State: db.LookAnswered}, nil }}
		c2 := aComputer(says)
		c2.every = time.Millisecond
		ends, told, asks := 0, 0, 0
		for i, turn := range c.turns {
			c2.end = func(text string) bool {
				if asks++; ends == 0 {
					ends = i + 1
				}
				if text != waitEnds || strings.Contains(text, "%") {
					t.Errorf("%s: it is asked to end with %q", name, text)
				}
				return asks == 1 && !c.over
			}
			says.unread = []db.TakeLooksRow{{ID: uuid.New(), Shows: true, Done: turn.done, Problem: turn.but}}
			call := "c"
			if turn.fast {
				call = fastBy + "1"
			}
			got, err := c2.tool(func(context.Context, devicePayload) error { return nil }).Result(agent.WithToolCallID(t.Context(), call), json.RawMessage(turn.args))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(got.Output, waitEnds) {
				told++
			}
			if !strings.Contains(got.Output, windowFollows) {
				t.Errorf("%s: it is told %q, and the window comes after that", name, got.Output)
			}
		}
		if ends != c.ends || told != c.told {
			t.Errorf("%s: it ends at %d and is told %d times, want %d and %d", name, ends, told, c.ends, c.told)
		}
	}
}

// What a run reads before its next request begins the counts of its waits and its rounds anew where its person said it, and
// not where their app told of something new by itself.
func TestTheirWordsBeginTheCountsAnew(t *testing.T) {
	t.Parallel()
	theirs, own := db.TakeSteersUnlessCancelledRow{Text: "and the second one"}, db.TakeSteersUnlessCancelledRow{Text: "something is new", Passing: true}
	for name, c := range map[string]struct {
		taken []db.TakeSteersUnlessCancelledRow
		anew  bool
	}{"none": {}, "the app's own": {taken: []db.TakeSteersUnlessCancelledRow{own}}, "theirs": {[]db.TakeSteersUnlessCancelledRow{theirs}, true}, "both": {[]db.TakeSteersUnlessCancelledRow{theirs, own}, true}} {
		c2 := aComputer(&sayings{})
		c2.waits, c2.rounds = waits{all: 5, empty: 2}, rounds{row: 3, failed: []tried{{steps: []string{"press 1"}}}}
		texts := c2.told(c.taken)
		if (c2.waits == waits{}) != c.anew || (c2.rounds.row == 0 && c2.rounds.failed == nil) != c.anew || len(texts) != len(c.taken) {
			t.Errorf("%s: it counts %+v and %+v, and is told %q", name, c2.waits, c2.rounds, texts)
		}
	}
	// A run with no computer reads them all the same.
	if got := (*computer)(nil).told([]db.TakeSteersUnlessCancelledRow{theirs, own}); !slices.Equal(got, []string{theirs.Text, own.Text}) {
		t.Errorf("with no computer it is told %q", got)
	}
}
