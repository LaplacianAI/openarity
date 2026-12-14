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
// Card, List, Divider, ChoicePicker and TextField, plus Table and Chart,
// which the basic catalog has no component for. A string takes a literal, or
// {"@path": "/pointer"} into the surface's data model, which must find it; a
// Chart's categories and values take a literal list, or a pointer to one.
package surface

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// Version is the A2UI protocol version the messages are written in.
	Version = "1.0"
	// CatalogID names the catalogue a surface is written against: the basic
	// catalog's components this package takes, Table and Chart. Adding a
	// component keeps the id: a channel is sent every surface's words, and
	// the dashboard, built into this binary, knows every component.
	CatalogID = "urn:openarity:a2ui:catalog:1"

	// root is the component every surface hangs from, as A2UI names it.
	root = "root"

	maxComponents = 60
	maxChildren   = 30
	maxDepth      = 6
	// MaxLabel is the most a label holds: a question, an option, a field's.
	MaxLabel   = 200
	maxText    = 2000
	maxCell    = 200
	maxColumns = 8
	maxRows    = 50
	// MaxOptions is the most a ChoicePicker has, and so the most a tap
	// names.
	MaxOptions = 12
	maxID      = 64
	// maxData is the data model, as the JSON the run wrote.
	maxData = 16 << 10
	// maxInput is everything a run sends for one surface.
	maxInput = 48 << 10
	// maxValue is a ChoicePicker's or TextField's value, kept as written.
	maxValue = 1 << 10
	// A Chart: as many series as the dashboard has colours told apart, and
	// as many points as a chat's picture can label.
	maxSeries     = 4
	maxCategories = 50
	maxUnit       = 20
	// maxMagnitude is the largest value a Chart takes, either side of zero:
	// past it a number reads as digits nobody can take in, and an axis's
	// arithmetic loses its precision.
	maxMagnitude = 1e15
	// minMagnitude is the smallest value other than zero a Chart takes:
	// below it a number in words is a run of zeros, and an axis has no step
	// to draw it with.
	minMagnitude = 1e-9
)

// separators are what a Chart's words put between its values, and the
// characters that read as them: a series name holding one would pass for
// another value.
const separators = ",:，：∶﹐﹕︰"

// The components, as A2UI names them; Table and Chart are ours.
const (
	textC         = "Text"
	rowC          = "Row"
	columnC       = "Column"
	cardC         = "Card"
	listC         = "List"
	dividerC      = "Divider"
	tableC        = "Table"
	choicePickerC = "ChoicePicker"
	textFieldC    = "TextField"
	chartC        = "Chart"
)

// The kinds of Chart: bars across, for names, and a line, for a series over
// time. One axis each; no pie, stack or area yet.
const (
	barChart  = "bar"
	lineChart = "line"
)

// Components are the names the catalogue holds, in the order a run is told.
var Components = []string{textC, columnC, rowC, cardC, listC, dividerC, tableC, chartC, choicePickerC, textFieldC}

// str is a string a component takes: a literal, or a pointer into the data
// model, which A2UI writes as {"@path": "/name"}.
type str struct {
	Lit  string
	Path string
}

func (s *str) UnmarshalJSON(b []byte) error {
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

func (s str) MarshalJSON() ([]byte, error) {
	if s.Path != "" {
		return json.Marshal(map[string]string{"@path": s.Path})
	}
	return json.Marshal(s.Lit)
}

// cell is one value of a Table, which a run may write as text, a number or
// a boolean.
type cell string

func (c *cell) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch v := v.(type) {
	case string:
		*c = cell(v)
	case float64:
		*c = cell(strconv.FormatFloat(v, 'f', -1, 64))
	case bool:
		*c = cell(strconv.FormatBool(v))
	default:
		return errors.New("a table cell is text, a number or true or false")
	}
	return nil
}

// number is one value of a Chart series.
type number float64

func (n *number) UnmarshalJSON(b []byte) error {
	var f float64
	if err := json.Unmarshal(b, &f); err != nil {
		return errors.New("a Chart's value is a number")
	}
	*n = number(f)
	return nil
}

// list is a Chart's categories or a series' values: written out, or
// {"@path": "/pointer"} to a list in the data model.
type list[T any] struct {
	Lit  []T
	Path string
}

func (l *list[T]) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '[' {
		var xs []*T
		if err := json.Unmarshal(b, &xs); err != nil {
			return fmt.Errorf("a list: %w", err)
		}
		l.Lit = make([]T, len(xs))
		for i, x := range xs {
			if x == nil {
				return fmt.Errorf("item %d of a list is null", i+1)
			}
			l.Lit[i] = *x
		}
		return nil
	}
	var p str
	if err := json.Unmarshal(b, &p); err != nil {
		return fmt.Errorf(`want a list, or {"@path": "/pointer"} to one: %w`, err)
	}
	if p.Path == "" {
		return errors.New(`want a list, or {"@path": "/pointer"} to one`)
	}
	l.Path = p.Path
	return nil
}

func (l list[T]) MarshalJSON() ([]byte, error) {
	if l.Path != "" {
		return json.Marshal(str{Path: l.Path})
	}
	return json.Marshal(l.Lit)
}

// series is one Chart line, or one colour of bars: its name and a value for
// each category.
type series struct {
	Name   string        `json:"name"`
	Values *list[number] `json:"values"`
}

// option is one choice of a ChoicePicker.
type option struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// component is one node of the surface. Which fields a component takes
// depends on its type (see takes); the rest are refused, not ignored.
type component struct {
	ID        string   `json:"id"`
	Component string   `json:"component"`
	Text      *str     `json:"text,omitempty"`
	Label     *str     `json:"label,omitempty"`
	Variant   string   `json:"variant,omitempty"`
	Child     string   `json:"child,omitempty"`
	Children  []string `json:"children,omitempty"`
	Columns   []string `json:"columns,omitempty"`
	Rows      [][]cell `json:"rows,omitempty"`
	Options   []option `json:"options,omitempty"`
	Value     *value   `json:"value,omitempty"`
	// A Chart's.
	Kind       string      `json:"kind,omitempty"`
	Title      *str        `json:"title,omitempty"`
	Unit       string      `json:"unit,omitempty"`
	Categories *list[cell] `json:"categories,omitempty"`
	Series     []series    `json:"series,omitempty"`
}

// value is a ChoicePicker's or TextField's value as A2UI writes it: text, a
// list of text, or a binding. A null is no value: JSON leaves the pointer nil.
type value struct {
	one   *string
	many  []string
	bound *str
}

func (v *value) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > maxValue {
		return fmt.Errorf("a value is %d bytes at most", maxValue)
	}
	bad := errors.New(`a value is text, a list of text, or {"@path": "/pointer"}`)
	if len(b) == 0 {
		return bad
	}
	switch b[0] {
	case '"':
		var x string
		if err := json.Unmarshal(b, &x); err != nil {
			return bad
		}
		v.one = &x
	case '[':
		var xs []*string
		if err := json.Unmarshal(b, &xs); err != nil {
			return bad
		}
		v.many = make([]string, len(xs))
		for i, x := range xs {
			if x == nil {
				return bad
			}
			v.many[i] = *x
		}
	case '{':
		var x str
		if err := json.Unmarshal(b, &x); err != nil || x.Path == "" {
			return bad
		}
		v.bound = &x
	default:
		return bad
	}
	return nil
}

func (v value) MarshalJSON() ([]byte, error) {
	switch {
	case v.one != nil:
		return json.Marshal(*v.one)
	case v.bound != nil:
		return json.Marshal(*v.bound)
	}
	return json.Marshal(v.many)
}

// takes is the fields each type takes beyond its id.
var takes = map[string][]string{
	textC:         {"text", "variant"},
	rowC:          {"children"},
	columnC:       {"children"},
	listC:         {"children"},
	cardC:         {"child"},
	dividerC:      nil,
	tableC:        {"columns", "rows"},
	choicePickerC: {"label", "options", "variant", "value"},
	textFieldC:    {"label", "variant", "value"},
	chartC:        {"kind", "title", "unit", "categories", "series"},
}

// variants is what each type's variant may be; "" is always allowed.
var variants = map[string][]string{
	textC:         {"body", "caption"},
	choicePickerC: {"mutuallyExclusive", "multipleSelection"},
	textFieldC:    {"shortText", "longText", "number"},
}

// Surface is a checked tree: only Parse makes one, so every rule holds.
type Surface struct {
	components []component
	data       map[string]any
}

// Parse reads what a run sent, {"components": [...], "dataModel": {...}},
// cleans every string it holds with clean (what the person must not be sent,
// such as characters they cannot see), and checks it. The error says what
// to change, as the model reads it.
func Parse(raw []byte, clean func(string) string) (Surface, error) {
	s, err := parse(raw, clean)
	if err != nil {
		return Surface{}, err
	}
	return s, nil
}

func parse(raw []byte, clean func(string) string) (Surface, error) {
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
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Surface{}, errors.New("the arguments are one object; there is more after it")
	}
	if len(in.Components) == 0 {
		return Surface{}, errors.New(`there are no components; a surface has at least one with the id "root"`)
	}
	if len(in.Components) > maxComponents {
		return Surface{}, fmt.Errorf("that is %d components; a surface has %d at most", len(in.Components), maxComponents)
	}
	s := Surface{components: make([]component, len(in.Components))}
	for i, r := range in.Components {
		d := json.NewDecoder(bytes.NewReader(r))
		d.DisallowUnknownFields()
		if err := d.Decode(&s.components[i]); err != nil {
			return Surface{}, fmt.Errorf("component %d is not valid: %w", i+1, err)
		}
	}
	if len(in.DataModel) > 0 && !bytes.Equal(bytes.TrimSpace(in.DataModel), []byte("null")) {
		if len(in.DataModel) > maxData {
			return Surface{}, fmt.Errorf("the dataModel is %d bytes; %d at most", len(in.DataModel), maxData)
		}
		if err := json.Unmarshal(in.DataModel, &s.data); err != nil {
			return Surface{}, fmt.Errorf("the dataModel is an object: %w", err)
		}
	}
	if err := s.clean(clean); err != nil {
		return Surface{}, err
	}
	return s, s.check()
}

// clean passes every string the surface stores through f, the data model's
// keys and the paths into them too: before the checks, so a length is what
// is kept and a path still finds its key. An id, or a child naming one, is
// refused rather than cleaned if f would change it: an id is a name, not
// words, so one holding what a person cannot see is a mistake or a trick.
// So are two data-model keys that clean to one, or a key that cleans to
// nothing: either would lose a value.
func (s *Surface) clean(f func(string) string) error {
	if f == nil {
		f = func(x string) string { return x }
	}
	cleanStr := func(v *str) {
		if v != nil {
			v.Lit, v.Path = f(v.Lit), f(v.Path)
		}
	}
	for i := range s.components {
		c := &s.components[i]
		for _, id := range append([]string{c.ID, c.Child}, c.Children...) {
			if f(id) != id {
				return fmt.Errorf("the id %q holds characters a person cannot see; an id is plain text", id)
			}
		}
		cleanStr(c.Text)
		cleanStr(c.Label)
		cleanStr(c.Title)
		c.Unit = f(c.Unit)
		if cs := c.Categories; cs != nil {
			cs.Path = f(cs.Path)
			for j := range cs.Lit {
				cs.Lit[j] = cell(f(string(cs.Lit[j])))
			}
		}
		for j := range c.Series {
			c.Series[j].Name = f(c.Series[j].Name)
			if v := c.Series[j].Values; v != nil {
				v.Path = f(v.Path)
			}
		}
		for j := range c.Columns {
			c.Columns[j] = f(c.Columns[j])
		}
		for _, r := range c.Rows {
			for j := range r {
				r[j] = cell(f(string(r[j])))
			}
		}
		for j := range c.Options {
			c.Options[j].Label = f(c.Options[j].Label)
			c.Options[j].Value = f(c.Options[j].Value)
		}
		if v := c.Value; v != nil {
			if v.one != nil {
				x := f(*v.one)
				v.one = &x
			}
			for j := range v.many {
				v.many[j] = f(v.many[j])
			}
			cleanStr(v.bound)
		}
	}
	var bad error
	var walk func(v any) any
	walk = func(v any) any {
		switch v := v.(type) {
		case string:
			return f(v)
		case map[string]any:
			out := make(map[string]any, len(v))
			for k, x := range v {
				nk := f(k)
				if _, dup := out[nk]; dup || (nk == "" && k != "") {
					bad = fmt.Errorf("the dataModel key %q reads as another key, or as nothing, once characters a person cannot see are gone", k)
				}
				out[nk] = walk(x)
			}
			return out
		case []any:
			out := make([]any, len(v))
			for i, x := range v {
				out[i] = walk(x)
			}
			return out
		}
		return v
	}
	if s.data != nil {
		if m, ok := walk(s.data).(map[string]any); ok {
			s.data = m
		}
	}
	return bad
}

// check is every rule a surface keeps, so a stored one needs none of them
// again: ids unique, each type's own fields only, every binding found, every
// child present, one parent each, the root reaching all, a depth a chat can
// show, and one question at most.
func (s Surface) check() error {
	byID := make(map[string]*component, len(s.components))
	asks := 0
	for i := range s.components {
		c := &s.components[i]
		if err := s.checkOne(*c); err != nil {
			return fmt.Errorf("component %q: %w", c.ID, err)
		}
		if _, dup := byID[c.ID]; dup {
			return fmt.Errorf("two components are called %q; ids are unique", c.ID)
		}
		byID[c.ID] = c
		if c.asks() {
			asks++
		}
	}
	if asks > 1 {
		return errors.New("a surface asks one thing, a ChoicePicker or a TextField; the answer is the person's next message")
	}
	if byID[root] == nil {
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
	if err := walk(root, 1); err != nil {
		return err
	}
	for _, c := range s.components {
		if !seen[c.ID] {
			return fmt.Errorf("%q is not under root; every component hangs from it", c.ID)
		}
	}
	return nil
}

func (c component) kids() []string {
	if c.Child != "" {
		return []string{c.Child}
	}
	return c.Children
}

func (c component) asks() bool { return c.Component == choicePickerC || c.Component == textFieldC }

// set is which fields the component was given, in one fixed order, so a
// refusal names the same field each time.
func (c component) set() []string {
	var out []string
	for _, f := range []struct {
		name string
		on   bool
	}{
		{"text", c.Text != nil},
		{"label", c.Label != nil},
		{"variant", c.Variant != ""},
		{"child", c.Child != ""},
		{"children", len(c.Children) > 0},
		{"columns", len(c.Columns) > 0},
		{"rows", len(c.Rows) > 0},
		{"options", len(c.Options) > 0},
		{"value", c.Value != nil},
		{"kind", c.Kind != ""},
		{"title", c.Title != nil},
		{"unit", c.Unit != ""},
		{"categories", c.Categories != nil},
		{"series", len(c.Series) > 0},
	} {
		if f.on {
			out = append(out, f.name)
		}
	}
	return out
}

// checkOne is one component's own rules: its id, the fields its type takes
// and no others, each within its bounds, and its bindings found.
func (s Surface) checkOne(c component) error {
	if c.ID == "" || len(c.ID) > maxID || strings.ContainsFunc(c.ID, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return fmt.Errorf("an id is 1 to %d characters of plain text", maxID)
	}
	allowed, ok := takes[c.Component]
	if !ok {
		return fmt.Errorf("%q is not a component here; the catalogue is %s", c.Component, strings.Join(Components, ", "))
	}
	for _, f := range c.set() {
		if !slices.Contains(allowed, f) {
			return fmt.Errorf("a %s does not take %s", c.Component, f)
		}
	}
	if c.Variant != "" && !slices.Contains(variants[c.Component], c.Variant) {
		return fmt.Errorf("a %s variant is one of %s", c.Component, strings.Join(variants[c.Component], ", "))
	}
	if c.Value != nil && c.Value.bound != nil {
		if err := s.fit(c.Value.bound, MaxLabel); err != nil {
			return err
		}
	}
	switch c.Component {
	case textC:
		if c.Text == nil {
			return errors.New("a Text takes text")
		}
		return s.fit(c.Text, maxText)
	case rowC, columnC, listC:
		if len(c.Children) == 0 || len(c.Children) > maxChildren {
			return fmt.Errorf("a %s takes 1 to %d children", c.Component, maxChildren)
		}
	case cardC:
		if c.Child == "" {
			return errors.New("a Card takes one child")
		}
	case tableC:
		return checkTable(c)
	case chartC:
		return s.checkChart(c)
	case choicePickerC:
		if n := len(c.Options); n < 2 || n > MaxOptions {
			return fmt.Errorf("a ChoicePicker has 2 to %d options", MaxOptions)
		}
		values := make(map[string]bool, len(c.Options))
		for _, o := range c.Options {
			if o.Label == "" || o.Value == "" || runes(o.Label) > MaxLabel || runes(o.Value) > MaxLabel {
				return fmt.Errorf("an option has a label and a value, each 1 to %d characters", MaxLabel)
			}
			// A tap's answer is stored, and read by the run, as the values
			// chosen, so two alike would read as one.
			if values[o.Value] {
				return fmt.Errorf("two options have the value %q; each is its own", o.Value)
			}
			values[o.Value] = true
		}
		return s.fit(c.Label, MaxLabel)
	case textFieldC:
		if c.Label == nil {
			return errors.New("a TextField takes a label, what it asks for")
		}
		if err := s.fit(c.Label, MaxLabel); err != nil {
			return err
		}
		if strings.TrimSpace(s.str(c.Label)) == "" {
			return errors.New("a TextField's label is empty; say what it asks for")
		}
	}
	return nil
}

func checkTable(c component) error {
	if n := len(c.Columns); n == 0 || n > maxColumns {
		return fmt.Errorf("a Table has 1 to %d columns", maxColumns)
	}
	if n := len(c.Rows); n == 0 || n > maxRows {
		return fmt.Errorf("a Table has 1 to %d rows", maxRows)
	}
	for _, h := range c.Columns {
		if runes(h) > maxCell {
			return fmt.Errorf("a column title is %d characters at most", maxCell)
		}
	}
	for i, r := range c.Rows {
		if len(r) != len(c.Columns) {
			return fmt.Errorf("row %d has the wrong number of cells: %d, and the table has %d columns", i+1, len(r), len(c.Columns))
		}
		for _, x := range r {
			if runes(string(x)) > maxCell {
				return fmt.Errorf("a cell is %d characters at most", maxCell)
			}
		}
	}
	return nil
}

// checkChart is a Chart's rules: a kind, a short title and unit, then its
// categories and its series.
func (s Surface) checkChart(c component) error {
	if c.Kind != barChart && c.Kind != lineChart {
		return fmt.Errorf("a Chart's kind is %s or %s", barChart, lineChart)
	}
	if err := s.fit(c.Title, MaxLabel); err != nil {
		return err
	}
	if runes(c.Unit) > maxUnit || strings.ContainsAny(c.Unit, "\n\r") {
		return fmt.Errorf("a Chart's unit is one line of %d characters at most", maxUnit)
	}
	n, err := s.checkCategories(c)
	if err != nil {
		return err
	}
	return s.checkSeries(c, n)
}

// checkCategories is 1 to 50 names, none blank, and how many there are. A
// pointer must find a list of them.
func (s Surface) checkCategories(c component) (int, error) {
	if c.Categories == nil {
		return 0, errors.New("a Chart takes categories, a name for each bar or point")
	}
	names, ok := s.categories(c)
	if !ok {
		return 0, fmt.Errorf("the path %q finds no list of names in dataModel", c.Categories.Path)
	}
	if n := len(names); n == 0 || n > maxCategories {
		return 0, fmt.Errorf("a Chart has 1 to %d categories", maxCategories)
	}
	seen := make(map[string]bool, len(names))
	for _, x := range names {
		key := oneLine(x)
		if key == "" {
			return 0, errors.New("a category needs a name; one is blank")
		}
		if runes(x) > maxCell {
			return 0, fmt.Errorf("a category is %d characters at most", maxCell)
		}
		// Read as words they are one line each, so two alike would be two
		// values nobody could tell apart.
		if seen[key] {
			return 0, fmt.Errorf("two categories are called %q; each is its own", key)
		}
		seen[key] = true
	}
	return len(names), nil
}

// checkSeries is 1 to 4 series, each named once, each with a value for
// every one of n categories.
func (s Surface) checkSeries(c component, n int) error {
	if k := len(c.Series); k == 0 || k > maxSeries {
		return fmt.Errorf("a Chart has 1 to %d series; show more as another Chart", maxSeries)
	}
	named := make(map[string]bool, len(c.Series))
	for i, sr := range c.Series {
		key, err := seriesName(sr.Name, i, len(c.Series) > 1)
		if err != nil {
			return err
		}
		if named[key] {
			return fmt.Errorf("two series are called %q; each is its own", key)
		}
		named[key] = true
		if err := s.checkValues(sr, n); err != nil {
			return err
		}
	}
	return nil
}

// seriesName checks the i-th series' name, and is it as its words read it,
// one line, to tell two alike. With several series the words name each
// value, "Mon: Done 3, Failed 0", so a name may not hold what separates them.
func seriesName(name string, i int, several bool) (string, error) {
	key := oneLine(name)
	if key == "" || runes(name) > MaxLabel {
		return "", fmt.Errorf("series %d needs a name, 1 to %d characters", i+1, MaxLabel)
	}
	if several && strings.ContainsAny(key, separators) {
		return "", fmt.Errorf("series %q: with several series a name holds no comma or colon, which separate a Chart's values in words", name)
	}
	return key, nil
}

// checkValues is a number for each of n categories, zero or between 1e-9
// and 1e15 either side of it.
func (s Surface) checkValues(sr series, n int) error {
	if sr.Values == nil {
		return fmt.Errorf("series %q has no values", sr.Name)
	}
	vs, ok := s.values(sr)
	if !ok {
		return fmt.Errorf("the path %q finds no list of numbers in dataModel", sr.Values.Path)
	}
	if len(vs) != n {
		return fmt.Errorf("series %q has %d values and the Chart %d categories; one value each", sr.Name, len(vs), n)
	}
	for _, v := range vs {
		if a := math.Abs(v); a > maxMagnitude || (a != 0 && a < minMagnitude) {
			return fmt.Errorf("series %q has the value %g; a Chart's values are 0, or 1e-9 to 1e15 either side of zero", sr.Name, v)
		}
	}
	return nil
}

// fit checks a literal's length, and that a binding finds a value a sentence
// can hold: a surface whose words are missing is not shown.
func (s Surface) fit(v *str, most int) error {
	if v == nil {
		return nil
	}
	if v.Path != "" {
		if _, ok := s.lookup(v.Path); !ok {
			return fmt.Errorf("the path %q finds no text, number or true or false in dataModel", v.Path)
		}
		return nil
	}
	if n := runes(v.Lit); n > most {
		return fmt.Errorf("that is %d characters; %d at most", n, most)
	}
	return nil
}

func runes(s string) int { return utf8.RuneCountInString(s) }

// Message is the surface as A2UI 1.0 writes it, a createSurface with its
// components and data, for a client that draws more than text. surfaceID
// names it: the call that showed it.
func (s Surface) Message(surfaceID string) (json.RawMessage, error) {
	create := map[string]any{
		"surfaceId": surfaceID, "catalogId": CatalogID, "components": s.components,
	}
	if len(s.data) > 0 {
		create["dataModel"] = s.data
	}
	return json.Marshal(map[string]any{"version": Version, "createSurface": create})
}

// Asks is whether the surface asks the person something, a ChoicePicker or
// a TextField, which their next message answers.
func (s Surface) Asks() bool {
	return slices.ContainsFunc(s.components, component.asks)
}
