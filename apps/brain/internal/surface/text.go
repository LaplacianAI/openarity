package surface

import (
	"fmt"
	"strconv"
	"strings"
)

// Plain is the surface as text, which every channel can send: the base a
// channel that draws more falls back to, and all of it for one that does not.
// A choice or a field is asked in words, and the person's answer is their
// next message.
func (s Surface) Plain() string {
	byID := make(map[string]Component, len(s.Components))
	for _, c := range s.Components {
		byID[c.ID] = c
	}
	var render func(id string) string
	render = func(id string) string {
		c := byID[id]
		switch c.Component {
		case Text:
			return s.str(c.Text)
		case Column:
			return join(c.Children, "\n", render)
		case Row:
			return join(c.Children, "   ", render)
		case Card:
			return render(c.Child)
		case List:
			var lines []string
			for _, k := range c.Children {
				if item := render(k); item != "" {
					lines = append(lines, "- "+strings.ReplaceAll(item, "\n", "\n  "))
				}
			}
			return strings.Join(lines, "\n")
		case Divider:
			return "---"
		case Table:
			return table(c)
		case ChoicePicker:
			return s.choice(c)
		case TextField:
			return "Tell me: " + s.str(c.Label)
		}
		return ""
	}
	return strings.TrimSpace(render(Root))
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
// that sets text in a proportional font cannot align columns, so none try.
func table(c Component) string {
	lines := []string{strings.Join(c.Columns, " | ")}
	for _, r := range c.Rows {
		cells := make([]string, len(r))
		for i, cell := range r {
			cells[i] = string(cell)
		}
		lines = append(lines, strings.Join(cells, " | "))
	}
	return strings.Join(lines, "\n")
}

// choice asks a question with numbered options, answered by number: the
// reply is the person's next message, so a number is all they need to write.
func (s Surface) choice(c Component) string {
	var b strings.Builder
	if q := s.str(c.Label); q != "" {
		b.WriteString(q + "\n")
	}
	for i, o := range c.Options {
		b.WriteString(strconv.Itoa(i+1) + ". " + o.Label + "\n")
	}
	if c.Variant == "multipleSelection" {
		b.WriteString("Reply with the numbers you want.")
	} else {
		b.WriteString("Reply with a number.")
	}
	return b.String()
}

// str is a string as the surface reads it: a literal, or what its path finds
// in the data model, text for a number or a boolean and nothing for the
// rest, which has no place in a sentence.
func (s Surface) str(v *Str) string {
	if v == nil {
		return ""
	}
	if v.Path == "" {
		return v.Lit
	}
	var cur any = s.Data
	for _, part := range strings.Split(strings.TrimPrefix(v.Path, "/"), "/") {
		if part == "" && v.Path == "/" {
			break
		}
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch node := cur.(type) {
		case map[string]any:
			cur = node[part]
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(node) {
				return ""
			}
			cur = node[i]
		default:
			return ""
		}
	}
	switch x := cur.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return fmt.Sprint(x)
	}
	return ""
}
