// Package surface is what a run shows a person beyond words: a small tree of
// components in the A2UI 1.0 format, kept to the few every channel can say.
//
// A run sends the components; this package checks them against a closed
// catalogue, so what is stored and shown is data and nothing else (no HTML,
// no script, no address a client would load), and renders them as text, which
// every channel can carry. A channel that can draw more draws from the
// stored message, never from what the model wrote.
//
// The catalogue is A2UI's basic catalog restricted to Text, Row, Column,
// Card, List, Divider, ChoicePicker and TextField, plus Table, which the
// basic catalog has no component for. A string takes a literal, or
// {"@path": "/pointer"} into the surface's data model.
package surface

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const (
	// Version is the A2UI protocol version the messages are written in.
	Version = "1.0"
	// CatalogID names the catalogue a surface is written against: the basic
	// catalog's components this package takes, and Table.
	CatalogID = "urn:openarity:a2ui:catalog:1"

	// Root is the component every surface hangs from, as A2UI names it.
	Root = "root"

	maxComponents = 60
	maxChildren   = 30
	maxDepth      = 6
	maxLabel      = 200
	maxText       = 2000
	maxCell       = 200
	maxColumns    = 8
	maxRows       = 50
	maxOptions    = 12
	maxID         = 64
	// maxData is the data model, as the JSON the run wrote.
	maxData = 16 << 10
	// maxInput is everything a run sends for one surface.
	maxInput = 48 << 10
	// maxValue is a ChoicePicker's or TextField's value, kept as written.
	maxValue = 1 << 10
)

// The components, as A2UI names them; Table is ours.
const (
	Text         = "Text"
	Row          = "Row"
	Column       = "Column"
	Card         = "Card"
	List         = "List"
	Divider      = "Divider"
	Table        = "Table"
	ChoicePicker = "ChoicePicker"
	TextField    = "TextField"
)

// Components are the names the catalogue holds, in the order a run is told.
var Components = []string{Text, Column, Row, Card, List, Divider, Table, ChoicePicker, TextField}

// Str is a string a component takes: a literal, or a pointer into the data
// model, which A2UI writes as {"@path": "/name"}.
type Str struct {
	Lit  string
	Path string
}

func (s *Str) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &s.Lit)
	}
	var bound struct {
		Path *string `json:"@path"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&bound); err != nil || bound.Path == nil {
		return errors.New(`want a string, or {"@path": "/pointer"}`)
	}
	if !strings.HasPrefix(*bound.Path, "/") {
		return fmt.Errorf("the path %q must start with /", *bound.Path)
	}
	s.Path = *bound.Path
	return nil
}

func (s Str) MarshalJSON() ([]byte, error) {
	if s.Path != "" {
		return json.Marshal(map[string]string{"@path": s.Path})
	}
	return json.Marshal(s.Lit)
}

// fit checks a literal's length; a bound string is as long as its data.
func (s *Str) fit(most int) error {
	if n := len([]rune(s.Lit)); n > most {
		return fmt.Errorf("that is %d characters; %d at most", n, most)
	}
	return nil
}

// Cell is one value of a Table, which a run may write as text, a number or
// a boolean.
type Cell string

func (c *Cell) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch v := v.(type) {
	case string:
		*c = Cell(v)
	case float64:
		*c = Cell(strconv.FormatFloat(v, 'f', -1, 64))
	case bool:
		*c = Cell(strconv.FormatBool(v))
	default:
		return errors.New("a table cell is text, a number or true or false")
	}
	return nil
}

// Option is one choice of a ChoicePicker.
type Option struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Component is one node of the surface. Which fields a component takes
// depends on its type (see check); the rest are refused, not ignored.
type Component struct {
	ID        string          `json:"id"`
	Component string          `json:"component"`
	Text      *Str            `json:"text,omitempty"`
	Label     *Str            `json:"label,omitempty"`
	Variant   string          `json:"variant,omitempty"`
	Child     string          `json:"child,omitempty"`
	Children  []string        `json:"children,omitempty"`
	Columns   []string        `json:"columns,omitempty"`
	Rows      [][]Cell        `json:"rows,omitempty"`
	Options   []Option        `json:"options,omitempty"`
	Value     json.RawMessage `json:"value,omitempty"`
}

// Surface is a checked tree: its components, and the data the bindings read.
type Surface struct {
	Components []Component
	Data       map[string]any
}

// Parse reads what a run sent, {"components": [...], "dataModel": {...}},
// and checks it. The error says what to change, as the model reads it.
func Parse(raw []byte) (Surface, error) {
	if len(raw) > maxInput {
		return Surface{}, fmt.Errorf("that is %d bytes; a surface is %d at most, so show less", len(raw), maxInput)
	}
	var in struct {
		Components []json.RawMessage `json:"components"`
		DataModel  json.RawMessage   `json:"dataModel"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return Surface{}, fmt.Errorf("the arguments are components and an optional dataModel: %w", err)
	}
	if len(in.Components) == 0 {
		return Surface{}, errors.New(`there are no components; a surface has at least one with the id "root"`)
	}
	if len(in.Components) > maxComponents {
		return Surface{}, fmt.Errorf("that is %d components; a surface has %d at most", len(in.Components), maxComponents)
	}
	s := Surface{Components: make([]Component, len(in.Components))}
	for i, r := range in.Components {
		d := json.NewDecoder(bytes.NewReader(r))
		d.DisallowUnknownFields()
		if err := d.Decode(&s.Components[i]); err != nil {
			return Surface{}, fmt.Errorf("component %d is not valid: %w", i+1, err)
		}
	}
	if len(in.DataModel) > 0 && !bytes.Equal(bytes.TrimSpace(in.DataModel), []byte("null")) {
		if len(in.DataModel) > maxData {
			return Surface{}, fmt.Errorf("the dataModel is %d bytes; %d at most", len(in.DataModel), maxData)
		}
		if err := json.Unmarshal(in.DataModel, &s.Data); err != nil {
			return Surface{}, fmt.Errorf("the dataModel is an object: %w", err)
		}
	}
	return s, s.check()
}

// check is every rule a surface keeps, so a stored one needs none of them
// again: ids unique, each type's own fields only, every child present, one
// parent each, the root reaching all, and a depth a chat can show.
func (s Surface) check() error {
	byID := make(map[string]*Component, len(s.Components))
	for i := range s.Components {
		c := &s.Components[i]
		if err := c.check(); err != nil {
			return fmt.Errorf("component %q: %w", c.ID, err)
		}
		if _, dup := byID[c.ID]; dup {
			return fmt.Errorf("two components are called %q; ids are unique", c.ID)
		}
		byID[c.ID] = c
	}
	if byID[Root] == nil {
		return errors.New(`no component has the id "root"; the surface hangs from it`)
	}
	seen := map[string]bool{}
	var walk func(id string, depth int) error
	walk = func(id string, depth int) error {
		c, ok := byID[id]
		if !ok {
			return fmt.Errorf("%q is named as a child and is not a component", id)
		}
		if seen[id] {
			return fmt.Errorf("%q is under two parents, or under itself; each component has one place", id)
		}
		if depth > maxDepth {
			return fmt.Errorf("it nests deeper than %d levels at %q; flatten it", maxDepth, id)
		}
		seen[id] = true
		for _, k := range c.kids() {
			if err := walk(k, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(Root, 1); err != nil {
		return err
	}
	for _, c := range s.Components {
		if !seen[c.ID] {
			return fmt.Errorf("%q is not under root; every component hangs from it", c.ID)
		}
	}
	return nil
}

func (c Component) kids() []string {
	if c.Child != "" {
		return []string{c.Child}
	}
	return c.Children
}

// check is one component's own rules: its id, and the fields its type takes
// and no others.
func (c Component) check() error {
	if c.ID == "" || len(c.ID) > maxID || strings.ContainsFunc(c.ID, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return fmt.Errorf("an id is 1 to %d characters of plain text", maxID)
	}
	has := map[string]bool{
		"text": c.Text != nil, "label": c.Label != nil, "variant": c.Variant != "", "child": c.Child != "",
		"children": len(c.Children) > 0, "columns": len(c.Columns) > 0, "rows": len(c.Rows) > 0,
		"options": len(c.Options) > 0, "value": len(c.Value) > 0,
	}
	var allowed []string
	switch c.Component {
	case Text:
		allowed = []string{"text", "variant"}
		if c.Text == nil {
			return errors.New("a Text takes text")
		}
		if err := c.Text.fit(maxText); err != nil {
			return err
		}
		if !slices.Contains([]string{"", "body", "caption"}, c.Variant) {
			return errors.New(`a Text variant is "body" or "caption"`)
		}
	case Row, Column, List:
		allowed = []string{"children"}
		if len(c.Children) == 0 || len(c.Children) > maxChildren {
			return fmt.Errorf("%s takes 1 to %d children", c.Component, maxChildren)
		}
	case Card:
		allowed = []string{"child"}
		if c.Child == "" {
			return errors.New("a Card takes one child")
		}
	case Divider:
		// Takes nothing.
	case Table:
		allowed = []string{"columns", "rows"}
		if n := len(c.Columns); n == 0 || n > maxColumns {
			return fmt.Errorf("a Table has 1 to %d columns", maxColumns)
		}
		if n := len(c.Rows); n == 0 || n > maxRows {
			return fmt.Errorf("a Table has 1 to %d rows", maxRows)
		}
		for _, h := range c.Columns {
			if len([]rune(h)) > maxCell {
				return fmt.Errorf("a column title is %d characters at most", maxCell)
			}
		}
		for i, r := range c.Rows {
			if len(r) != len(c.Columns) {
				return fmt.Errorf("row %d has %d cells and the table has %d columns", i+1, len(r), len(c.Columns))
			}
			for _, cell := range r {
				if len([]rune(string(cell))) > maxCell {
					return fmt.Errorf("a cell is %d characters at most", maxCell)
				}
			}
		}
	case ChoicePicker:
		allowed = []string{"label", "options", "variant", "value"}
		if n := len(c.Options); n < 2 || n > maxOptions {
			return fmt.Errorf("a ChoicePicker has 2 to %d options", maxOptions)
		}
		for _, o := range c.Options {
			if o.Label == "" || len([]rune(o.Label)) > maxLabel || len(o.Value) > maxLabel {
				return fmt.Errorf("an option has a label of 1 to %d characters, and a value", maxLabel)
			}
		}
		if !slices.Contains([]string{"", "mutuallyExclusive", "multipleSelection"}, c.Variant) {
			return errors.New(`a ChoicePicker variant is "mutuallyExclusive" or "multipleSelection"`)
		}
		if err := c.fitLabel(); err != nil {
			return err
		}
	case TextField:
		allowed = []string{"label", "variant", "value"}
		if c.Label == nil {
			return errors.New("a TextField takes a label, what it asks for")
		}
		if !slices.Contains([]string{"", "shortText", "longText", "number"}, c.Variant) {
			return errors.New(`a TextField variant is "shortText", "longText" or "number"`)
		}
		if err := c.fitLabel(); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%q is not a component here; the catalogue is %s", c.Component, strings.Join(Components, ", "))
	}
	for field, set := range has {
		if set && !slices.Contains(allowed, field) {
			return fmt.Errorf("%s does not take %s", c.Component, field)
		}
	}
	if len(c.Value) > maxValue {
		return fmt.Errorf("a value is %d bytes at most", maxValue)
	}
	return nil
}

func (c Component) fitLabel() error {
	if c.Label == nil {
		return nil
	}
	return c.Label.fit(maxLabel)
}

// Asks is whether the surface asks the person something they answer, so the
// run waits for it: a ChoicePicker or a TextField.
func (s Surface) Asks() bool {
	for _, c := range s.Components {
		if c.Component == ChoicePicker || c.Component == TextField {
			return true
		}
	}
	return false
}

// Message is the surface as A2UI 1.0 writes it, a createSurface with its
// components and data, for a client that draws more than text. surfaceID
// names it: the call that showed it.
func (s Surface) Message(surfaceID string) (json.RawMessage, error) {
	create := map[string]any{
		"surfaceId": surfaceID, "catalogId": CatalogID, "components": s.Components,
	}
	if len(s.Data) > 0 {
		create["dataModel"] = s.Data
	}
	return json.Marshal(map[string]any{"version": Version, "createSurface": create})
}
