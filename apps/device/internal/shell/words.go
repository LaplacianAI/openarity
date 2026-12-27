package shell

import (
	"strings"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// tame leaves out what a terminal would act on, and what turns round how a text is read:
// an agent's words, and a server's, may hold what someone else wrote.
func tame(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) && !unicode.Is(unicode.Bidi_Control, r) {
			return r
		}
		return -1
	}, s)
}

// clean is a name on one line.
func clean(s string) string { return strings.Join(strings.Fields(tame(s)), " ") }

// Tame and Clean are for what else draws what others wrote.
func Tame(s string) string  { return tame(s) }
func Clean(s string) string { return clean(s) }

// with adds a part to a question, where the title has not all of it.
func (a *Ask) with(what, text string) {
	if text = strings.TrimSpace(tame(text)); text != "" && !strings.Contains(a.Title, text) {
		a.Body = append(a.Body, Part{what, text})
	}
}

// WhoAnswers is whom they can talk to, and how: "Just talk, and Helper answers. Say
// “Coder” or “Research” first to turn to them, and “Helper” to come back."
func WhoAnswers(bots []agents.Bot) string {
	hears, names := "", []string(nil)
	for _, b := range bots {
		if b.Word == "" {
			hears = clean(b.Agent)
		} else {
			names = append(names, "“"+clean(b.Word)+"”")
		}
	}
	var out []string
	if hears != "" {
		out = append(out, "Just talk, and "+hears+" answers.")
	}
	if n := len(names); n > 0 {
		turn := "Say " + names[0]
		if n > 1 {
			turn = "Say " + strings.Join(names[:n-1], ", ") + " or " + names[n-1]
		}
		if turn += " first to turn to them"; hears != "" {
			turn += ", and “" + hears + "” to come back"
		}
		out = append(out, turn+".")
	}
	if len(out) == 0 {
		return "Nobody answers there yet: an admin adds agents to the app's channel."
	}
	return strings.Join(out, " ")
}
