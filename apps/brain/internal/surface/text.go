package surface

import (
	"strconv"
	"strings"
)

// Plain is the surface as text, which every channel can send: the base a
// channel that draws more falls back to, and all of it for one that does not.
// A choice or a field is asked in words, and the person's answer is their
// next message. Only a Text keeps its line breaks: a label, an option or a
// cell is one line, so none can pass for another.
func (s Surface) Plain() string {
	return strings.TrimSpace(s.plain(s.byID(), root))
}

func (s Surface) byID() map[string]component {
	byID := make(map[string]component, len(s.components))
	for _, c := range s.components {
		byID[c.ID] = c
	}
	return byID
}

// plain is one component and all under it as text.
func (s Surface) plain(byID map[string]component, id string) string {
	render := func(id string) string { return s.plain(byID, id) }
	c := byID[id]
	switch c.Component {
	case textC:
		return s.str(c.Text)
	case columnC:
		return join(c.Children, "\n", render)
	case rowC:
		return join(c.Children, "   ", render)
	case cardC:
		return render(c.Child)
	case listC:
		var lines []string
		for _, k := range c.Children {
			if item := render(k); item != "" {
				lines = append(lines, "- "+strings.ReplaceAll(item, "\n", "\n  "))
			}
		}
		return strings.Join(lines, "\n")
	case dividerC:
		// Not ---, which a Markdown channel reads as a heading's underline.
		return "———"
	case tableC:
		return table(c)
	case chartC:
		return s.chart(c)
	case choicePickerC:
		return s.choice(c)
	case textFieldC:
		return "Tell me: " + oneLine(s.str(c.Label))
	}
	return ""
}

func join(ids []string, sep string, render func(string) string) string {
	var parts []string
	for _, id := range ids {
		if p := render(id); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, sep)
}

// table is a header and its rows, a line each, cells between bars: a channel
// that sets text in a proportional font cannot align columns, so none try. A
// bar in a cell is escaped, so it cannot pass for a column.
func table(c component) string {
	line := func(cells []string) string {
		for i, x := range cells {
			cells[i] = strings.ReplaceAll(oneLine(x), "|", `\|`)
		}
		return strings.Join(cells, " | ")
	}
	lines := []string{line(append([]string(nil), c.Columns...))}
	for _, r := range c.Rows {
		cells := make([]string, len(r))
		for i, x := range r {
			cells[i] = string(x)
		}
		lines = append(lines, line(cells))
	}
	return strings.Join(lines, "\n")
}

// chart is a Chart's numbers in words, which a person reads where the
// chart is not drawn: its title, with the unit, then a line a category.
// Several series name each value.
func (s Surface) chart(c component) string {
	head := oneLine(s.str(c.Title))
	if u := oneLine(c.Unit); u != "" {
		head = strings.TrimSpace(head + " (" + u + ")")
	}
	names, _ := s.categories(c)
	values := make([][]float64, len(c.Series))
	for i, sr := range c.Series {
		values[i], _ = s.values(sr)
	}
	var lines []string
	if head != "" {
		lines = append(lines, head)
	}
	for j, name := range names {
		var parts []string
		for i, sr := range c.Series {
			n := figure(values[i][j])
			if len(c.Series) > 1 {
				n = oneLine(sr.Name) + " " + n
			}
			parts = append(parts, n)
		}
		lines = append(lines, oneLine(name)+": "+strings.Join(parts, ", "))
	}
	return strings.Join(lines, "\n")
}

// figure is a Chart's value in words: every digit (1e15 at most), and a
// zero never signed.
func figure(v float64) string {
	if v == 0 {
		v = 0
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// choice asks a question with numbered options, answered by number: the
// reply is the person's next message, so a number is all they need to write.
func (s Surface) choice(c component) string {
	var b strings.Builder
	if q := oneLine(s.str(c.Label)); q != "" {
		b.WriteString(q + "\n")
	}
	for i, o := range c.Options {
		b.WriteString(strconv.Itoa(i+1) + ". " + oneLine(o.Label) + "\n")
	}
	if c.Variant == "multipleSelection" {
		b.WriteString("Reply with the numbers you want.")
	} else {
		b.WriteString("Reply with a number.")
	}
	return b.String()
}

// oneLine is s with its line breaks as spaces.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// str is a string as the surface reads it: a literal, or what its path finds
// in the data model.
func (s Surface) str(v *str) string {
	if v == nil {
		return ""
	}
	if v.Path == "" {
		return v.Lit
	}
	out, _ := s.lookup(v.Path)
	return out
}

// categories is a Chart's names: the list written, or the one its pointer
// finds, each text, a number or true or false.
func (s Surface) categories(c component) ([]string, bool) {
	return resolve(s, *c.Categories, scalar,
		func(x cell) string { return string(x) })
}

// values is a series' numbers: the list written, or the one its pointer
// finds, numbers alone.
func (s Surface) values(sr series) ([]float64, bool) {
	return resolve(s, *sr.Values, func(x any) (float64, bool) {
		f, ok := x.(float64)
		return f, ok
	}, func(x number) float64 { return float64(x) })
}

// resolve is a list as a Chart reads it: the one written, each item as
// written, or the one its pointer finds in the data model, each item as
// found, refused if one is not what the list holds.
func resolve[T, U any](s Surface, l list[T], found func(any) (U, bool), written func(T) U) ([]U, bool) {
	if l.Path == "" {
		out := make([]U, len(l.Lit))
		for i, x := range l.Lit {
			out[i] = written(x)
		}
		return out, true
	}
	at, ok := s.find(l.Path)
	items, isList := at.([]any)
	if !ok || !isList {
		return nil, false
	}
	out := make([]U, len(items))
	for i, x := range items {
		if out[i], ok = found(x); !ok {
			return nil, false
		}
	}
	return out, true
}

// lookup follows a JSON pointer (RFC 6901) into the data model to a value a
// sentence can hold: text, a number or true or false.
func (s Surface) lookup(path string) (string, bool) {
	found, ok := s.find(path)
	if !ok {
		return "", false
	}
	return scalar(found)
}

func scalar(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(x), true
	}
	return "", false
}

// find follows a JSON pointer into the data model. An array index is digits
// with no leading zero, and ~ escapes only ~0 and ~1.
func (s Surface) find(path string) (any, bool) {
	var cur any = s.data
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		part, ok := unescape(part)
		if !ok {
			return nil, false
		}
		switch node := cur.(type) {
		case map[string]any:
			if cur, ok = node[part]; !ok {
				return nil, false
			}
		case []any:
			i, ok := index(part)
			if !ok || i >= len(node) {
				return nil, false
			}
			cur = node[i]
		default:
			return nil, false
		}
	}
	return cur, true
}

func unescape(part string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(part); i++ {
		if part[i] != '~' {
			b.WriteByte(part[i])
			continue
		}
		if i+1 == len(part) || (part[i+1] != '0' && part[i+1] != '1') {
			return "", false
		}
		if part[i+1] == '0' {
			b.WriteByte('~')
		} else {
			b.WriteByte('/')
		}
		i++
	}
	return b.String(), true
}

func index(part string) (int, bool) {
	if part == "" || len(part) > 9 || (len(part) > 1 && part[0] == '0') {
		return 0, false
	}
	for _, r := range part {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	i, err := strconv.Atoi(part)
	return i, err == nil
}
