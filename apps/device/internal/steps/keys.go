package steps

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Mods are the keys held down with another.
type Mods uint8

const (
	Main    Mods = 1 << iota // the system's own: ⌘ on a Mac
	Shift                    //
	Control                  //
	Option                   // Alt on other keyboards
)

// Keys is one key with those held down with it. Which switch each is on a
// keyboard is for a system's hands to know.
type Keys struct {
	Key  string
	Mods Mods
}

var (
	mods = map[string]Mods{
		"cmd": Main, "command": Main, "⌘": Main, "shift": Shift, "⇧": Shift, "ctrl": Control, "control": Control, "⌃": Control,
		"opt": Option, "option": Option, "alt": Option, "⌥": Option,
	}
	// named are the keys with a name longer than what they write.
	named = []string{
		"return", "tab", "space", "delete", "esc", "home", "end", "page up", "page down", "left", "right", "up", "down",
	}
	otherwise = map[string]string{
		"enter": "return", "backspace": "delete", "escape": "esc", "pageup": "page up", "pagedown": "page down",
		"arrow left": "left", "arrow right": "right", "arrow up": "up", "arrow down": "down",
		"left arrow": "left", "right arrow": "right", "up arrow": "up", "down arrow": "down",
		"plus": "=", "minus": "-", "comma": ",",
	}
	single = regexp.MustCompile("^[a-z0-9=\\-\\[\\]';\\\\,/.`]$")
)

// ParseKeys reads keys the ways a model may write them: "cmd+shift+T",
// "Command-Y", "⌘Y".
func ParseKeys(s string) (Keys, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, sign := range []string{"⌘", "⇧", "⌃", "⌥"} {
		s = strings.ReplaceAll(s, sign, sign+"+")
	}
	parts := strings.Split(strings.TrimSuffix(s, "+"), "+")
	if len(parts) == 1 && len(s) > 1 {
		parts = strings.Split(s, "-")
	}
	var out Keys
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if m, ok := mods[p]; ok && i < len(parts)-1 {
			out.Mods |= m
			continue
		}
		if name, ok := otherwise[p]; ok {
			p = name
		}
		if p == "" {
			continue
		}
		if out.Key != "" || !single.MatchString(p) && !slices.Contains(named, p) {
			return Keys{}, false
		}
		out.Key = p
	}
	return out, out.Key != ""
}

// String is the keys as an agent writes them.
func (k Keys) String() string {
	var out strings.Builder
	for _, m := range []struct {
		mod  Mods
		name string
	}{{Control, "ctrl"}, {Option, "opt"}, {Shift, "shift"}, {Main, "cmd"}} {
		if k.Mods&m.mod != 0 {
			out.WriteString(m.name + "+")
		}
	}
	return out.String() + k.Key
}

// Moves is whether the keys only move about, mark text or close something
// small, whatever the app. They are named one by one with what may be held
// down: on a Mac the main key with an arrow opens a file, and with esc it ends
// apps.
func (k Keys) Moves() bool {
	switch k.Key {
	case "esc":
		return k.Mods == 0
	case "tab", "home", "end", "page up", "page down":
		return k.Mods&^Shift == 0
	case "left", "right", "up", "down":
		return k.Mods&^(Shift|Option) == 0 || k.Mods == Control // Control goes to the next desktop, or word
	}
	return false
}

// Letters is a text as it may be typed with real keys. There a line break is a
// press of Return, which sends a message in a chat and runs a command in a
// terminal, and a tab leaves the field: each becomes a space. All hands that
// type go by it.
func Letters(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\t', r == '\v', r == '\f', r == '\u0085', r == '\u2028', r == '\u2029':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, breaks.Replace(s))
}

// breaks are the ways to end a line that are more than one sign, or an old one.
var breaks = strings.NewReplacer("\r\n", "\n", "\r", "\n")
