// Package steps is what an agent writes to work an app: one step a line, each
// carried out as soon as its line is whole. The lines come from a model, so
// any of them may be nonsense. What cannot be read for certain is not done.
package steps

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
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
// its name, the field that the cursor is in, or a point of the picture. With both a number and a name, the name
// is what the agent takes that number for, and it has to be checked: List.Pick
// does.
type Target struct {
	Item  int
	Name  string
	Here  bool // the field that the cursor is in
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
	Why  string // what keys do, where the agent says so
	// Way is what the mouse is dragged along, where that is more than from one place to another: one line
	// after the other, as Lines reads them. On is where the first begins, and To where the last ends.
	Way string
}

var (
	// ErrWords is a line that is no step: the agent is talking.
	ErrWords = errors.New("not a step")
	// ErrUnclear is a line that starts as a step does and cannot be read for
	// certain. What comes after may count on it, so nothing after it may be
	// done.
	ErrUnclear = errors.New("a step that cannot be read")
)

var (
	// starts is a verb, with a letter of any size, and what follows it.
	starts = regexp.MustCompile(`(?i)^(press|open|type|add|enter|menu|key|click|double[- ]click|right[- ]click|hover|drag|scroll|web|look|see|say)\b\s*(.*)$`)
	// bullet is what some models put before a step.
	bullet = regexp.MustCompile(`^(?:[-*•]\s+|\d{1,3}[.)]\s+)`)
	// leads is what else may stand before one. A line with it may be a step or
	// talk of one: "Then press 3", "Step 2: press 3", "<b>press</b> 3", "OK press
	// 3".
	leads = regexp.MustCompile("(?i)^(?:(?:" + orders + "|ok|okay|so|sure|yes|no)\\b|<[^<>]*>|[^\\pL\"“])+")
	// ordered is a lead that says a step comes. After any other, what is no step
	// for certain is one only if it works something, or says what exactly: "Great,
	// open the settings and look around" is talk.
	ordered = regexp.MustCompile("(?i)\\b(?:" + orders + ")\\b|<")
	exactly = regexp.MustCompile(`(?i)["“\d]|(?:^| )['‘]\pL|^(?:press|type|enter|drag|(?:(?:double|right)[- ])?click)\b`)
	// opener is any other few words set off from a step: "Done. Press 3", "Got
	// it, press Send".
	// One that tells is of a sentence about what comes: "I'll reply, press Send
	// and tell you". The steps themselves come after it.
	opener = regexp.MustCompile(`^[\pL']+(?: [\pL']+){0,2}(?: ?[-–—]|[,.:;!])+ `)
	tells  = regexp.MustCompile(`(?i)^(?:i|we|let|to|if|when|once|after|before)\b`)

	number = regexp.MustCompile(`^(?:item )?#?(\d{1,6})(?:\s+of the list)?(?:\s+|[.;]?$)`)
	point  = regexp.MustCompile(`^\(?(\d{1,5})\s*,\s*(\d{1,5})\)?(?:\s+|$)`)
	period = regexp.MustCompile(`^[.;]?$`) // what may follow a step that is whole
	// app is a name with no quotes: one word, or a few that each start as a
	// name does. "Open questions remain" is no app. "Open Issues" is one, and
	// nothing goes by that name, so nothing is done.
	app = regexp.MustCompile(`^(?:\S+|(?:[\p{Lu}\p{N}]\S*)(?: [\p{Lu}\p{N}]\S*){1,4})$`)
)

// orders are the words before a step that say it is one.
const orders = "then|now|next|first|second|third|finally|lastly|and|also|please|step|action|command"

// Parse reads one line. Its error is ErrWords or ErrUnclear.
func Parse(line string) (Step, error) {
	s := bare(bullet.ReplaceAllString(strings.TrimSpace(line), ""))
	out, err := read(s)
	if !errors.Is(err, ErrWords) {
		return out, err
	}
	for _, before := range []*regexp.Regexp{leads, opener} {
		lead := before.FindString(s)
		lead += leads.FindString(s[len(lead):])
		after := s[len(lead):]
		if in, rest, ok := quoted(after); ok && period.MatchString(strings.TrimSpace(rest)) {
			after = in // all of it in quotes
		}
		if after == s {
			continue
		}
		_, err := read(after)
		if err == nil || errors.Is(err, ErrUnclear) && (ordered.MatchString(lead) || exactly.MatchString(after) && !tells.MatchString(lead)) {
			return Step{}, fmt.Errorf("%w: %s", ErrUnclear, s)
		}
	}
	return Step{}, ErrWords
}

// bare takes off the signs a model may put around a step, or around its verb:
// "**press 3**.", "`press` 3". Those in a text it quotes are the text's own.
func bare(s string) string {
	for _, mark := range []string{"**", "__", "`", "**"} {
		in, ok := strings.CutPrefix(strings.TrimSpace(s), mark)
		if !ok {
			continue
		}
		whole := strings.TrimRight(in, ".;")
		first := strings.IndexAny(in+`"`, `"“`) // where a text begins
		if inner, ok := strings.CutSuffix(whole, mark); ok {
			s = inner + in[len(whole):]
		} else if at := strings.Index(in[:first], mark); at >= 0 {
			s = in[:at] + in[at+len(mark):]
		}
	}
	return strings.TrimSpace(s)
}

func read(s string) (Step, error) {
	g := starts.FindStringSubmatch(s)
	if g == nil {
		return Step{}, ErrWords
	}
	verb := Verb(strings.ReplaceAll(strings.ToLower(g[1]), "-", " "))
	shape, ok := shapes[verb]
	if !ok { // a letter that only looks like one: to a pattern "preſs" is "press"
		return Step{}, fmt.Errorf("%w: %s", ErrUnclear, s)
	}
	out, err := shape(strings.TrimSpace(g[2]))
	if errors.Is(err, ErrWords) {
		return Step{}, ErrWords
	}
	if err != nil {
		return Step{}, fmt.Errorf("%w: %s", ErrUnclear, s)
	}
	out.Verb = verb
	return out, nil
}

// shapes is how what follows each verb is read. None of them passes over what
// it does not know: "press 3 - do not" is not a press of 3.
var shapes = map[Verb]func(rest string) (Step, error){
	Press: onItem, Enter: inField,
	Type: intoItem, Add: intoItem,
	Click: atPlace, DoubleClick: atPlace, RightClick: atPlace, Hover: atPlace,
	Drag: drags, Open: opens, Scroll: scrolls, Menu: menu, Key: key, Web: address,
	Look: stops, See: stops, Say: says,
}

// target reads what a step is about from the start of s, and gives the rest.
// After a number may come the name the agent takes it for, in quotes.
func target(s string) (on Target, rest string, err error) {
	if g := number.FindStringSubmatch(s); g != nil {
		if on.Item, err = strconv.Atoi(g[1]); err != nil || on.Item == 0 {
			return on, s, ErrUnclear
		}
		return on, s[len(g[0]):], nil
	}
	name, rest, ok := quoted(s)
	if !ok || strings.TrimSpace(name) == "" {
		return on, s, ErrUnclear
	}
	return Target{Name: name}, strings.TrimSpace(rest), nil
}

// named adds the name after a number, if there is one.
func (t Target) named(rest string) (Target, string) {
	if name, after, ok := quoted(rest); ok && t.Item > 0 && strings.TrimSpace(name) != "" {
		t.Name, rest = name, strings.TrimSpace(after)
	}
	return t, rest
}

func onItem(rest string) (Step, error) {
	on, rest, err := target(rest)
	on, rest = on.named(rest)
	if err != nil || !period.MatchString(rest) {
		return Step{}, ErrUnclear
	}
	return Step{On: on}, nil
}

// here is a field that no name is known of, as in a window that is yet to open: the one
// that the cursor is in.
var here = regexp.MustCompile(`(?i)^here(?:\s+|[.;]?$)`)

// inField reads a field.
func inField(rest string) (Step, error) {
	if at := here.FindString(rest); at != "" && period.MatchString(rest[len(at):]) {
		return Step{On: Target{Here: true}}, nil
	}
	return onItem(rest)
}

// intoItem reads a field and a text. Some models write what is there now
// before what is to be, so of several texts it is the last. One that starts
// where another ends is none: a model that doubles the quotes in a text, as in
// "He said ""yes""", means one text, and nobody can tell which. Nor is an
// empty one after another, which would clear the field.
func intoItem(rest string) (Step, error) {
	on := Target{}
	if at := here.FindString(rest); at != "" {
		on.Here, rest = true, rest[len(at):]
	} else {
		var err error
		if on, rest, err = target(rest); err != nil {
			return Step{}, err
		}
	}
	text, rest, ok := quoted(rest)
	if !ok {
		return Step{}, ErrUnclear
	}
	for {
		next, after, ok := quoted(strings.TrimSpace(rest))
		if !ok {
			break
		}
		if next == "" || rest == strings.TrimSpace(rest) {
			return Step{}, ErrUnclear
		}
		text, rest = next, after
	}
	if !period.MatchString(strings.TrimSpace(rest)) {
		return Step{}, ErrUnclear
	}
	return Step{On: on, Text: text}, nil
}

// place is a target, or a point of the picture.
func place(s string) (on Target, rest string, err error) {
	g := point.FindStringSubmatch(s)
	if g == nil {
		return target(s)
	}
	on.Point = true
	on.X, _ = strconv.ParseFloat(g[1], 64) // digits, a few of them
	on.Y, _ = strconv.ParseFloat(g[2], 64)
	return on, s[len(g[0]):], nil
}

// atPlace reads a place and what the agent sees there. A point has no name of
// its own, so what it sees is how the person will know what is clicked.
func atPlace(rest string) (Step, error) {
	on, rest, err := place(rest)
	if err != nil {
		return Step{}, err
	}
	out := Step{}
	if on.Point {
		out.Text, rest, _ = quotedOr(rest)
	} else {
		on, rest = on.named(rest)
	}
	if out.On = on; !period.MatchString(rest) {
		return Step{}, ErrUnclear
	}
	return out, nil
}

func fromTo(rest string) (Step, error) {
	from, rest, err := place(rest)
	if err != nil {
		return Step{}, err
	}
	from, rest = from.named(rest)
	rest, ok := strings.CutPrefix(rest, "to ")
	if !ok && (!from.Point || !point.MatchString(rest)) { // two places need no word between
		return Step{}, ErrUnclear
	}
	to, rest, err := place(strings.TrimSpace(rest))
	if err != nil {
		return Step{}, err
	}
	out := Step{On: from}
	if to.Point {
		out.Text, rest, _ = quotedOr(rest)
	} else {
		to, rest = to.named(rest)
	}
	if out.To = to; !period.MatchString(rest) {
		return Step{}, ErrUnclear
	}
	return out, nil
}

// drags reads where from and where to, or a longer way.
func drags(rest string) (Step, error) {
	out, err := fromTo(rest)
	if err != nil && point.MatchString(rest) {
		return along(rest)
	}
	if err == nil && out.On.Point && out.On == out.To { // that would be a click
		return Step{}, ErrUnclear
	}
	return out, err
}

// pointsMost is through how many places one drag goes at most.
const pointsMost = 1000

// between is what stands between two lines, where the button is let go.
var between = regexp.MustCompile(`^[/|]\s*`)

// next is a place of a way, and what may stand right after one.
var (
	next  = regexp.MustCompile(`^\(?(\d{1,5})\s*,\s*(\d{1,5})\)?`)
	after = regexp.MustCompile(`^(?:\s|[/|.;]|$)`)
)

// along reads lines, a place after the other, and what they are. One of them may be a dot, as an eye is in
// a face, with its place once or more often. Dots alone would be clicks.
func along(rest string) (Step, error) {
	out, n, here := Step{}, 0, 0 // places in all, and in this line
	var begins Target            // of this line
	moves := false               // one of them does
	var way []string
	ends := func() {
		if here == 1 {
			way = append(way, out.To.String())
		}
		here = 0
	}
	for {
		if at := between.FindString(rest); at != "" {
			if here == 0 {
				return Step{}, ErrUnclear
			}
			ends()
			way, rest = append(way, "/"), rest[len(at):]
			continue
		}
		at := next.FindString(rest)
		if at == "" || !after.MatchString(rest[len(at):]) {
			break
		}
		on, _, _ := place(at)
		if n++; n > pointsMost {
			return Step{}, ErrUnclear
		}
		if n == 1 {
			out.On = on
		}
		if here++; here == 1 {
			begins = on
		}
		moves = moves || on != begins
		way, out.To, rest = append(way, on.String()), on, strings.TrimSpace(rest[len(at):])
	}
	if here == 0 || !moves {
		return Step{}, ErrUnclear
	}
	ends()
	out.Text, rest, _ = quotedOr(rest)
	if out.Way = strings.Join(way, " "); !period.MatchString(rest) {
		return Step{}, ErrUnclear
	}
	return out, nil
}

// Lines is what a drag goes along, each line by its places.
func (s Step) Lines() (lines [][]Target) {
	if s.Way == "" {
		return [][]Target{{s.On, s.To}}
	}
	for line := range strings.SplitSeq(s.Way, "/") {
		var one []Target
		for at := range strings.FieldsSeq(line) {
			if on, _, err := place(at); err == nil && on.Point {
				one = append(one, on)
			}
		}
		if len(one) > 0 {
			lines = append(lines, one)
		}
	}
	return lines
}

func opens(rest string) (Step, error) {
	if on, after, err := target(rest); err == nil && on.Item > 0 {
		if on, after = on.named(after); period.MatchString(after) {
			return Step{On: on}, nil
		}
		return Step{}, ErrUnclear
	}
	return alone(rest, app.MatchString)
}

// menu reads a path, in quotes or not. As an agent is told each name in quotes,
// it may write them so: "File" > "Save".
func menu(rest string) (Step, error) {
	if g := quotedPath.FindString(rest); g != "" {
		rest = strings.NewReplacer(`"`, "", "“", "", "”", "").Replace(g)
	}
	return alone(rest, func(s string) bool { return strings.ContainsAny(s, ">→›") })
}

var quotedPath = regexp.MustCompile(`^(?:"[^"]+"|“[^”]+”)(?:\s*[>→›]\s*(?:"[^"]+"|“[^”]+”))+[.;]?$`)

// key reads keys, and after these, in quotes, what they do.
func key(rest string) (Step, error) {
	if g := keyWhy.FindStringSubmatch(rest); g != nil {
		if _, ok := ParseKeys(g[1]); ok {
			if why, after, ok := quoted(g[2]); ok && strings.TrimSpace(why) != "" && period.MatchString(strings.TrimSpace(after)) {
				return Step{Text: g[1], Why: strings.TrimSpace(why)}, nil
			}
		}
	}
	return alone(rest, func(s string) bool { _, ok := ParseKeys(s); return ok })
}

var keyWhy = regexp.MustCompile(`^["“]([^"”]+)["”]\s+(["“].*)$`)

func address(rest string) (Step, error) {
	return alone(rest, func(s string) bool { return !strings.ContainsAny(s, " \t") })
}

func scrolls(rest string) (Step, error) {
	if way, at, ok := strings.Cut(strings.TrimSpace(rest), " "); ok {
		if on, after, err := place(strings.TrimSpace(at)); err == nil && on.Point && period.MatchString(after) {
			out, err := scrolls(way)
			out.On = on
			return out, err
		}
	}
	out, err := alone(strings.ToLower(rest), func(s string) bool { return s == "up" || s == "down" })
	if out.Text != "up" && out.Text != "down" {
		return Step{}, ErrUnclear
	}
	return out, err
}

// stops reads what follows look and see: nothing, or it is talk, as in "look
// at the third one". A remark, as in "look # at the list", is neither.
func stops(rest string) (Step, error) {
	switch {
	case period.MatchString(rest), strings.EqualFold(strings.TrimSuffix(rest, "."), "again"):
		return Step{}, nil
	case strings.ContainsAny(rest[:1], "#/([{<"):
		return Step{}, ErrUnclear
	}
	return Step{}, ErrWords
}

func says(rest string) (Step, error) {
	text, after, ok := quotedOr(rest)
	if !ok || !period.MatchString(after) { // it left the quotes out, or uses them in what it says
		text = clean(strings.Trim(rest, `"`))
	}
	if strings.TrimSpace(text) == "" {
		return Step{}, ErrWords
	}
	return Step{Text: text}, nil
}

// alone reads one text in quotes and nothing else; or, where a model left the
// quotes out, what is plain enough without them.
func alone(rest string, plain func(string) bool) (Step, error) {
	text, after, ok := quoted(rest)
	if !ok {
		text, after = clean(strings.TrimSuffix(rest, ";")), ""
		// The full stop ends the line, unless nothing is left without it: it
		// is a key too.
		if short, ok := strings.CutSuffix(text, "."); ok && plain(short) {
			text = short
		}
		if !plain(text) || strings.ContainsAny(text, `"“”`) {
			return Step{}, ErrUnclear
		}
	}
	if strings.TrimSpace(text) == "" || !period.MatchString(strings.TrimSpace(after)) {
		return Step{}, ErrUnclear
	}
	return Step{Text: text}, nil
}

// quotedOr is quoted, or nothing where no quote starts.
func quotedOr(s string) (text, rest string, ok bool) {
	if text, rest, ok = quoted(s); ok {
		return text, strings.TrimSpace(rest), true
	}
	return "", s, false
}

// quoted reads a text in quotes from the start of s, straight or curly, and
// gives the rest as it stands. It ends with the quote that closes it, so that
// the other kind may stand in it, and curly ones may stand in curly ones.
func quoted(s string) (text, rest string, ok bool) {
	first, size := utf8.DecodeRuneInString(s)
	if first != '"' && first != '“' {
		return "", s, false
	}
	var in strings.Builder // with every straight quote in it escaped
	depth, escaped := 1, false
	for i, r := range s[size:] {
		switch {
		case escaped:
			escaped = false
		case r == '\\':
			escaped = true
		case first == '"' && r == '"', first == '“' && r == '”':
			depth--
		case first == '“' && r == '“':
			depth++
		case r == '"':
			in.WriteByte('\\')
		}
		if depth == 0 {
			return unescape(in.String()), s[size+i+utf8.RuneLen(r):], true
		}
		in.WriteRune(r)
	}
	return "", s, false // it never ends
}

// unescape reads the escapes in a text, or, where one of them is none, as in
// "50% \d off", the few that matter.
func unescape(s string) string {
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
	case t.Here:
		return "here"
	case t.Item > 0 && t.Name != "":
		return strconv.Itoa(t.Item) + " " + quote(t.Name)
	case t.Item > 0:
		return strconv.Itoa(t.Item)
	}
	return quote(t.Name)
}

// quote writes a text as quoted reads it.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`).Replace(s) + `"`
}

// String is the step as an agent writes it.
func (s Step) String() string {
	out := string(s.Verb)
	if s.Way != "" {
		out += " " + s.Way
		if s.Text != "" {
			out += " " + quote(s.Text)
		}
		return out
	}
	if s.On != (Target{}) {
		out += " " + s.On.String()
	}
	if s.To != (Target{}) {
		out += " to " + s.To.String()
	}
	switch {
	case s.Verb == Scroll && s.On.Point:
		out = string(s.Verb) + " " + s.Text + " " + s.On.String()
	case s.Verb == Scroll:
		out += " " + s.Text
	case s.Why != "":
		out += " " + quote(s.Text) + " " + quote(s.Why)
	case s.Text != "" || s.Verb == Type || s.Verb == Add:
		out += " " + quote(s.Text)
	}
	return out
}
