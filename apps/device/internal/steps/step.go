// Package steps is what an agent writes to work an app: one step a line, each
// carried out as soon as its line is whole. The lines come from a model, so
// any of them may be nonsense.
package steps

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Verb is what a step does.
type Verb string

const (
	Press       Verb = "press"
	Open        Verb = "open" // an item of the list, or an app
	Type        Verb = "type" // in place of what is there
	Add         Verb = "add"  // at the end of what is there
	Enter       Verb = "enter"
	Menu        Verb = "menu"
	Key         Verb = "key"
	Click       Verb = "click"
	DoubleClick Verb = "double click"
	RightClick  Verb = "right click"
	Hover       Verb = "hover"
	Drag        Verb = "drag"
	Scroll      Verb = "scroll"
	Web         Verb = "web"
	Look        Verb = "look" // stop, for a fresh list
	See         Verb = "see"  // stop, for a picture
	Say         Verb = "say"
)

// Target is what a step is about: an item of the list by its number, one by
// its name, or a point of the picture.
type Target struct {
	Item  int
	Name  string
	Point bool
	X, Y  float64
}

// Step is one line, read.
type Step struct {
	Verb Verb
	On   Target
	To   Target // where a drag ends
	// Text is what to type or say, the app, address, command or keys, up or
	// down for a scroll, or what the agent sees at a point.
	Text string
}

var (
	// ErrWords is a line that is no step: the agent is talking.
	ErrWords = errors.New("not a step")
	// ErrUnclear is a line that starts as a step does and cannot be read. What
	// comes after may count on it, so nothing after it may be done.
	ErrUnclear = errors.New("a step that cannot be read")
)

var (
	quoted = `"((?:[^"\\]|\\.)*)"`
	// line is a step, with the bullet or the number some models put first.
	line    = regexp.MustCompile(`^(?:[-*•]\s*|\d+[.)]\s+)?(press|open|type|add|enter|menu|key|click|double[- ]click|right[- ]click|hover|drag|scroll|web|look|see|say)\b\s*(.*)$`)
	remark  = regexp.MustCompile(`\s{2,}#[^"]*$`) // as the examples it was shown have
	atItem  = regexp.MustCompile(`^(?:item )?#?(\d{1,6})(?:\s+(.*))?$`)
	atName  = regexp.MustCompile(`^` + quoted + `\s*(.*)$`)
	atPoint = regexp.MustCompile(`^\(?(\d{1,5})\s*,\s*(\d{1,5})\)?\s*(.*)$`)
	// texts is a text alone. Some models write the old one before it.
	texts = regexp.MustCompile(`^(?:` + quoted + `\s+)*` + quoted + `\s*$`)

	straight = strings.NewReplacer("“", `"`, "”", `"`)
)

// Parse reads one line. Its error is ErrWords or ErrUnclear.
func Parse(s string) (Step, error) {
	s = straight.Replace(strings.Trim(strings.TrimSpace(s), "`"))
	g := line.FindStringSubmatch(remark.ReplaceAllString(s, ""))
	if g == nil {
		return Step{}, ErrWords
	}
	out, rest := Step{Verb: Verb(strings.ReplaceAll(g[1], "-", " "))}, strings.TrimSpace(g[2])
	ok := false
	switch out.Verb {
	case Look, See:
		if rest != "" {
			return Step{}, ErrWords // "look at the third one"
		}
		ok = true
	case Say:
		out.Text = text(rest)
		if out.Text == "" {
			return Step{}, ErrWords
		}
		ok = true
	case Press, Enter:
		out.On, _, ok = target(rest, false)
	case Type, Add:
		if out.On, rest, ok = target(rest, false); ok {
			g := texts.FindStringSubmatch(rest)
			if ok = g != nil; ok {
				out.Text = unquote(g[len(g)-1])
			}
		}
	case Click, DoubleClick, RightClick, Hover:
		out.On, rest, ok = target(rest, true)
		out.Text = text(rest)
	case Drag:
		if out.On, rest, ok = target(rest, true); ok {
			if rest, ok = strings.CutPrefix(rest, "to "); ok {
				out.To, rest, ok = target(rest, true)
				out.Text = text(rest)
			}
		}
	case Open:
		if on, after, isItem := target(rest, false); isItem && on.Item > 0 && after == "" {
			out.On, ok = on, true
			break
		}
		out.Text = text(rest)
		ok = out.Text != ""
	case Scroll:
		out.Text = strings.ToLower(text(rest))
		ok = out.Text == "up" || out.Text == "down"
	case Menu, Key, Web:
		out.Text = text(rest)
		ok = out.Text != ""
	}
	if !ok {
		return Step{}, fmt.Errorf("%w: %s", ErrUnclear, s)
	}
	return out, nil
}

// target reads what a step is about from the start of s, and gives what is
// left. Only the mouse goes to a point.
func target(s string, mouse bool) (on Target, rest string, ok bool) {
	if g := atPoint.FindStringSubmatch(s); g != nil && mouse {
		x, _ := strconv.ParseFloat(g[1], 64)
		y, _ := strconv.ParseFloat(g[2], 64)
		return Target{Point: true, X: x, Y: y}, g[3], true
	}
	if g := atItem.FindStringSubmatch(s); g != nil {
		n, _ := strconv.Atoi(g[1])
		return Target{Item: n}, g[2], n > 0
	}
	if g := atName.FindStringSubmatch(s); g != nil {
		name := unquote(g[1])
		return Target{Name: name}, g[2], strings.TrimSpace(name) != ""
	}
	return Target{}, s, false
}

// text is what stands in quotes, or everything where a model left them out.
func text(s string) string {
	if g := texts.FindStringSubmatch(s); g != nil {
		return unquote(g[len(g)-1])
	}
	return clean(strings.Trim(s, `" `))
}

func unquote(s string) string {
	if out, err := strconv.Unquote(`"` + s + `"`); err == nil {
		return clean(out)
	}
	return clean(strings.NewReplacer(`\n`, "\n", `\t`, "\t", `\"`, `"`, `\\`, `\`).Replace(s))
}

// clean leaves out what is no letter, sign or line break: a model may write
// the code of a key.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
}

func (t Target) String() string {
	switch {
	case t.Point:
		return fmt.Sprintf("%.0f,%.0f", t.X, t.Y)
	case t.Item > 0:
		return strconv.Itoa(t.Item)
	}
	return strconv.Quote(t.Name)
}

// String is the step as an agent writes it.
func (s Step) String() string {
	out := string(s.Verb)
	if s.On != (Target{}) {
		out += " " + s.On.String()
	}
	if s.To != (Target{}) {
		out += " to " + s.To.String()
	}
	switch {
	case s.Verb == Scroll:
		out += " " + s.Text
	case s.Text != "" || s.Verb == Type || s.Verb == Add:
		out += " " + strconv.Quote(s.Text)
	}
	return out
}
