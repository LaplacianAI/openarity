package screen

import (
	"slices"
	"strings"
)

// Menus are the commands an app offers in its menus, read as a View is.
type Menus []Item

const (
	menusMost   = 2600 // bytes of all the menus
	menuMost    = 36   // commands of one menu
	underMost   = 14   // commands of a menu within it
	commandMost = 60   // letters of a command's name: a history lists whole titles
)

// String writes them for an agent, a line for each menu: what can be chosen
// now, and in brackets what is under it.
func (m Menus) String() string {
	inside := map[int][]int{}
	for i, t := range m {
		inside[t.Parent] = append(inside[t.Parent], i)
	}
	var list func(menu, most int) []string
	list = func(menu, most int) (out []string) {
		for _, i := range inside[menu] {
			t := m[i]
			switch {
			case i <= menu || len(out) >= most:
			case t.Kind == Menu:
				out = append(out, list(i, most-len(out))...)
			case oneLine(t.Name) == "" || !t.Enabled:
			default:
				name := bare(t.Name, commandMost)
				if under := list(i, underMost); len(under) > 0 {
					name += " (" + strings.Join(under, ", ") + ")"
				}
				out = append(out, name)
			}
		}
		return out
	}
	var b strings.Builder
	for i, t := range m {
		if t.Kind != MenuName || oneLine(t.Name) == "" {
			continue
		}
		all := list(i, menuMost)
		if len(all) == 0 {
			continue
		}
		room := menusMost - b.Len() - len("…\n")
		line := bare(t.Name, commandMost) + ": " + strings.Join(all, ", ")
		for len(line) > room && len(all) > 1 { // as many whole commands as fit
			all = all[:len(all)-1]
			line = bare(t.Name, commandMost) + ": " + strings.Join(all, ", ") + ", …"
		}
		if len(line) > room {
			b.WriteString("…\n")
			break
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// Find is the command an agent names by its path, as "View > Sort By > Name",
// and the name of the menu in the bar that it is in. Each part of the path
// has to be there, in order; some between them may be left out. Of several
// commands the path fits, it is the one it names in full, or none.
func (m Menus) Find(path string) (command Item, menu string, ok bool) {
	var parts []string
	for _, p := range strings.FieldsFunc(path, func(r rune) bool { return r == '>' || r == '→' || r == '›' }) {
		if p = menuName(p); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return Item{}, "", false
	}
	var got, whole []int
	for i, t := range m {
		if t.Kind != Command || menuName(t.Name) != parts[len(parts)-1] {
			continue
		}
		to := m.to(i)
		if !holds(to, parts) {
			continue
		}
		got = append(got, i)
		if len(to) == len(parts) {
			whole = append(whole, i)
		}
	}
	if len(got) > 1 {
		got = whole
	}
	if len(got) != 1 {
		return Item{}, "", false
	}
	if top := View(m).in(got[0], MenuName); top >= 0 {
		menu = m[top].Name
	}
	return m[got[0]], menu, true
}

// to is the way to a command: the names of the menus it is in, from the bar,
// and its own.
func (m Menus) to(i int) []string {
	var out []string
	for p := range View(m).around(i) {
		if name := menuName(m[p].Name); name != "" && m[p].Kind != Menu {
			out = append(out, name)
		}
	}
	slices.Reverse(out)
	return out
}

// holds is whether all has each of parts, in their order.
func holds(all, parts []string) bool {
	for _, s := range all {
		if len(parts) > 0 && s == parts[0] {
			parts = parts[1:]
		}
	}
	return len(parts) == 0
}
