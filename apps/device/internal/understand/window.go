package understand

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// Model is a small model that decides, wherever it runs.
type Model interface {
	// Ask is how likely each answer to a question is, as things stand: from 0 to 1,
	// for every one of them. Where one is missing it is an error, as a press may go
	// by it.
	Ask(ctx context.Context, state Facts, q Question) (map[string]float64, error)
}

// Question is what such a model is asked: the answers there are, and what each of
// them means. YesOrNo is that they are Yes and No.
type Question struct {
	Text    string
	Answers Facts
	YesOrNo bool
}

// The answers to a yes or a no, as such models name them.
const (
	Yes = "true"
	No  = "false"
)

// Facts are names and what each stands for, in the order they are told. A small
// model minds it: with the same ones in another order 48 windows of 60 went along
// where 55 had.
type Facts []Fact

type Fact struct {
	Name string
	Is   any
}

// MarshalJSON is an object with its fields in order.
func (f Facts) MarshalJSON() ([]byte, error) {
	out := []byte{'{'}
	for i, fact := range f {
		name, err := json.Marshal(fact.Name)
		if err != nil {
			return nil, err
		}
		is, err := json.Marshal(fact.Is)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			out = append(out, ',')
		}
		out = append(append(append(out, name...), ':'), is...)
	}
	return append(out, '}'), nil
}

// Window tells whether something said is about the window in front, which goes
// along then. Rules look first, and then the model, if there is one. Off, no window
// goes along, and an agent looks for itself.
type Window struct {
	Model Model
	Off   bool
}

const (
	inWindow = "the window in front"
	// surely is how likely it has to be. Both together, 55 of 60 windows that
	// were needed went along, and 19 of 60 that were not (TestTheWindowGoesAlong).
	surely = .8
	// guessIn is how long the model has. A window it said nothing of in time stays
	// here: an agent that needs it looks, a second later.
	guessIn = 400 * time.Millisecond
)

var aboutWindow = Question{
	Text: "What does this request need?",
	Answers: Facts{
		{inWindow, "reading, changing or answering something in it, or doing something on this computer"},
		{"the team's agents", "agents, memory of past work, other services, research, a schedule, facts, or anything that is not in the window"},
	},
}

// About is whether what they said is about the window in front.
func (w Window) About(ctx context.Context, said string, front act.Sight) bool {
	switch {
	case w.Off:
		return false
	case Points(said):
		return true
	case w.Model == nil:
		return false
	}
	ctx, done := context.WithTimeout(ctx, guessIn)
	defer done()
	likely, err := w.Model.Ask(ctx, Facts{
		{"heard", said}, {"window in front", front.App.Name + ": " + front.Title}, {"in it", front.Names},
	}, aboutWindow)
	return err == nil && likely[inWindow] >= surely
}

// things are what stands in a window, by the words people have for it.
const things = `(?:mails?|e-?mails?|messages?|page|tabs?|window|screen|form|fields?|box|boxes|buttons?|links?|files?|folders?|sheet|rows?|columns?|cells?|slides?|paragraphs?|sentences?|headings?|titles?|pictures?|photos?|images?|comments?|cart|basket|document|doc|pdf|chat|thread|post|menu|list|table|chart|text|selection|attachments?|function|line|error|invoice|description|caption|video|song|track|playlist|search box|address bar|terminal)`

var (
	// pointing is a word that points at what is in front of them, unless it points
	// at a time.
	pointing = regexp.MustCompile(`(?i)\b(?:this|these|here|those)\b( (?:(?:last|past|next|coming) )?(?:week|weekend|month|morning|afternoon|evening|night|year|quarter|time)\b)?`)
	// onScreen says where: "on my screen".
	onScreen = regexp.MustCompile(`(?i)\bon (?:the|my) screen\b|\bin front of me\b|\blooking at\b`)
	// oneOf is one of the things there: "the second one", "that mail".
	oneOf = regexp.MustCompile(`(?i)\bthe (?:\w+ ){1,2}ones?\b|\bthe other\b|\bthat (?:` + things + `|one)\b`)
	// byHand begins with what hands do to a window, after what people say first. Some
	// of these words are names as well, or begin something else: "Mark said", "next
	// week", "play some jazz".
	byHand = regexp.MustCompile(`(?i)^(?:(?:um+|uh+|er+|hey|hi|ok|okay|so|well|just|now|then|and|also|please|can you|could you|would you|will you|let.?s|i want to|i.?d like to)\b[, ]*)*(?:` +
		`(?:click|press|tap|scroll|select|tick|untick|highlight|type|paste|copy|cut|undo|redo|zoom|crop|rotate|drag|drop|close|minimi[sz]e|maximi[sz]e|reply|accept|decline|reject|forward|rename|archive|sort|filter|fill|attach|unmute|go back)\b` +
		`|(?:answer|mark|star|play|skip|mute|go to|next|previous) (?:this|that|it|these|those|them|him|her|the|my|all|as|page|slide|tab|track|song|one)\b)`)
	// theThing is one of the things there: "the last paragraph", "his comments".
	theThing = regexp.MustCompile(`(?i)\b(?:the|my|his|her|their|all|any|each)(?: \w+){0,2} ` + things + `\b`)
)

// Here is whether they point at the window in front with a word for it: "this",
// "here", "on my screen". That is surer than Points: an agent at work goes on there.
func Here(said string) bool {
	return onScreen.MatchString(said) || slices.ContainsFunc(pointing.FindAllStringSubmatch(said, -1), func(m []string) bool { return m[1] == "" })
}

// Points is whether what they said points at the window in front, as far as rules
// can tell.
func Points(said string) bool {
	return Here(said) || oneOf.MatchString(said) || byHand.MatchString(strings.TrimSpace(said)) || theThing.MatchString(said)
}
