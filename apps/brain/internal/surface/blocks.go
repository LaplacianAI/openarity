package surface

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Kind is what a block is, as a chat draws it.
type Kind string

const (
	// BlockText is words: a Text, a Row's cells on one line, or a
	// TextField's question, which every channel asks in words.
	BlockText Kind = "text"
	// BlockList is a List's items, each one's words.
	BlockList Kind = "list"
	// BlockTable is a Table's columns and rows.
	BlockTable Kind = "table"
	// BlockDivider is a Divider.
	BlockDivider Kind = "divider"
	// BlockChoice is a ChoicePicker, which a channel with controls draws as
	// buttons, a menu or a poll.
	BlockChoice Kind = "choice"

	// The kinds below are the brain's own messages, an approval's or a
	// delegate's, built in Go: show's catalogue never makes them.

	// BlockHeader is a short title, in Text: "Approve Bash?".
	BlockHeader Kind = "header"
	// BlockContext is a small line beside the words, in Text: who speaks,
	// how long is left, how to answer by typing.
	BlockContext Kind = "context"
	// BlockFields is label and value pairs, in Fields: a call's arguments.
	BlockFields Kind = "fields"
)

// Field is one label and its value; a value with no label stands alone.
type Field struct {
	Label, Value string
}

// Block is one piece of a surface as a chat shows it: a channel draws the
// kinds it knows and writes Text for the rest, so it never needs the tree.
type Block struct {
	Kind Kind
	// Text is the block as plain text, as Plain writes it.
	Text    string
	Items   []string
	Columns []string
	Rows    [][]string
	Choice  *Choice
	Fields  []Field
}

// Choice is a ChoicePicker: its question, its options in order, and whether
// several may be chosen.
type Choice struct {
	Label   string
	Options []Option
	Multi   bool
}

// Option is one choice: what the person reads, and what a tap names.
type Option struct {
	Label, Value string
}

// Pick is the options at these positions, counted from 0, in the options'
// order: false if one names no option, one is named twice, or several are
// chosen where one may be. A tap names options by position, which every
// platform's control can carry, where a value may be too long for one.
func (c Choice) Pick(at []int) ([]Option, bool) {
	if len(at) == 0 || (!c.Multi && len(at) > 1) {
		return nil, false
	}
	want := make(map[int]bool, len(at))
	for _, i := range at {
		if i < 0 || i >= len(c.Options) || want[i] {
			return nil, false
		}
		want[i] = true
	}
	var out []Option
	for i, o := range c.Options {
		if want[i] {
			out = append(out, o)
		}
	}
	return out, true
}

// Blocks is the surface flattened into what a chat can show, in order: a
// Column and a Card give their children's blocks, a Row is one line, a List
// its items. Every block carries its words, so a channel that draws a kind
// it does not know writes them instead.
func (s Surface) Blocks() []Block {
	byID := s.byID()
	var out []Block
	var walk func(id string)
	walk = func(id string) {
		c := byID[id]
		switch c.Component {
		case columnC:
			for _, k := range c.Children {
				walk(k)
			}
			return
		case cardC:
			walk(c.Child)
			return
		}
		b := Block{Kind: BlockText, Text: s.plain(byID, id)}
		switch c.Component {
		case listC:
			b.Kind = BlockList
			for _, k := range c.Children {
				if item := s.plain(byID, k); item != "" {
					b.Items = append(b.Items, item)
				}
			}
		case dividerC:
			b.Kind = BlockDivider
		case tableC:
			b.Kind = BlockTable
			b.Columns = make([]string, len(c.Columns))
			for i, h := range c.Columns {
				b.Columns[i] = oneLine(h)
			}
			for _, r := range c.Rows {
				row := make([]string, len(r))
				for i, x := range r {
					row[i] = oneLine(string(x))
				}
				b.Rows = append(b.Rows, row)
			}
		case choicePickerC:
			b.Kind = BlockChoice
			b.Choice = s.choiceOf(c)
		}
		if b.Kind == BlockText && strings.TrimSpace(b.Text) == "" {
			return
		}
		out = append(out, b)
	}
	walk(root)
	return out
}

// Choice is the surface's ChoicePicker, which a tap answers; a surface has
// one at most.
func (s Surface) Choice() (Choice, bool) {
	for _, c := range s.components {
		if c.Component == choicePickerC {
			return *s.choiceOf(c), true
		}
	}
	return Choice{}, false
}

// Chart is a Chart as a chat that draws pictures draws it: checked, so
// every series has a value for each category, 1e-9 to 1e15 or zero, and
// its words, a line a category, are its block's Text.
type Chart struct {
	// Kind is "bar", across, for names, or "line", over time.
	Kind        string
	Title, Unit string
	Categories  []string
	Series      []Series
}

// Series is one line of a Chart, or one colour of its bars.
type Series struct {
	Name   string
	Values []float64
}

// Line is whether the chart is a line over time rather than bars across.
func (c Chart) Line() bool { return c.Kind == lineChart }

// FirstChart is the surface's first Chart in the order it is drawn, the
// one a chat that shows pictures is sent a picture of: false with none, or
// with one whose lists do not resolve to a value a series for each category.
func (s Surface) FirstChart() (Chart, bool) {
	byID := s.byID()
	var first *component
	var walk func(id string)
	walk = func(id string) {
		c := byID[id]
		if first != nil {
			return
		}
		if c.Component == chartC {
			first = &c
			return
		}
		for _, k := range c.kids() {
			walk(k)
		}
	}
	walk(root)
	if first == nil {
		return Chart{}, false
	}
	return s.chartOf(*first)
}

// chartOf is a Chart component as read: its words on one line and its
// lists resolved. False where a list does not resolve, or a series has not
// a value for each category; a checked surface has neither.
func (s Surface) chartOf(c component) (Chart, bool) {
	ch := Chart{Kind: c.Kind, Title: oneLine(s.str(c.Title)), Unit: oneLine(c.Unit)}
	names, ok := s.categories(c)
	if !ok {
		return ch, false
	}
	for _, n := range names {
		ch.Categories = append(ch.Categories, oneLine(n))
	}
	for _, sr := range c.Series {
		vs, ok := s.values(sr)
		if !ok || len(vs) != len(names) {
			return ch, false
		}
		ch.Series = append(ch.Series, Series{Name: oneLine(sr.Name), Values: vs})
	}
	return ch, true
}

func (s Surface) choiceOf(c component) *Choice {
	ch := &Choice{Label: oneLine(s.str(c.Label)), Multi: c.Variant == "multipleSelection"}
	for _, o := range c.Options {
		ch.Options = append(ch.Options, Option{Label: oneLine(o.Label), Value: o.Value})
	}
	return ch
}

// Detail is the detail of a step a run told its person: the createSurface
// message of one that shows a surface, and the delegate whose it is, which
// the reply's text names before its words; empty for the run answering. A
// delegate's words carry By alone. The runtime writes it and the gateway
// reads it.
type Detail struct {
	Surface json.RawMessage `json:"surface,omitempty"`
	By      string          `json:"by,omitempty"`
}

// SaidBy is a delegate's words as its reply's text carries them, its name
// first, for a platform that draws nothing apart; the words alone for the
// run answering. SplitSaid reads it back.
func SaidBy(by, words string) string {
	if by == "" {
		return words
	}
	return by + ": " + words
}

// SplitSaid is a reply's text SaidBy wrote, as the name to draw on a line of
// its own and the words under it: the name once taken off, and on one line.
func SplitSaid(by, text string) (name, words string) {
	if by == "" {
		return "", text
	}
	return oneLine(by), strings.TrimPrefix(text, SaidBy(by, ""))
}

// FromDetail reads a reply's detail back into its surface, checked again as
// FromMessage does, and By on one line; an error for one that holds none or
// no longer reads.
func FromDetail(detail []byte) (Surface, Detail, error) {
	var d Detail
	if err := json.Unmarshal(detail, &d); err != nil {
		return Surface{}, Detail{}, fmt.Errorf("not a surface's detail: %w", err)
	}
	s, _, err := FromMessage(d.Surface)
	if err != nil {
		return Surface{}, Detail{}, err
	}
	// An agent's name may hold a newline, and a channel draws By on one line
	// before the surface, as it does a label.
	d.By = oneLine(d.By)
	return s, d, nil
}

// FromMessage reads a createSurface message Message wrote, and its surface
// id, checking it again as Parse does: a channel draws from what was stored,
// so a row changed since, or one written by an older brain, is refused
// rather than trusted.
func FromMessage(raw []byte) (Surface, string, error) {
	var m struct {
		Version       string `json:"version"`
		CreateSurface *struct {
			SurfaceID  string          `json:"surfaceId"`
			CatalogID  string          `json:"catalogId"`
			Components json.RawMessage `json:"components"`
			DataModel  json.RawMessage `json:"dataModel,omitempty"`
		} `json:"createSurface"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Surface{}, "", fmt.Errorf("not a createSurface message: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Surface{}, "", errors.New("more after the message")
	}
	c := m.CreateSurface
	switch {
	case m.Version != Version:
		return Surface{}, "", fmt.Errorf("version %q, not %s", m.Version, Version)
	case c == nil:
		return Surface{}, "", errors.New("no createSurface")
	case c.CatalogID != CatalogID:
		return Surface{}, "", fmt.Errorf("catalog %q, not ours", c.CatalogID)
	case c.SurfaceID == "" || len(c.SurfaceID) > maxID:
		return Surface{}, "", fmt.Errorf("a surface id is 1 to %d bytes", maxID)
	}
	in, err := json.Marshal(struct {
		Components json.RawMessage `json:"components"`
		DataModel  json.RawMessage `json:"dataModel,omitempty"`
	}{c.Components, c.DataModel})
	if err != nil {
		return Surface{}, "", err
	}
	s, err := parse(in, nil)
	if err != nil {
		return Surface{}, "", err
	}
	return s, c.SurfaceID, nil
}
