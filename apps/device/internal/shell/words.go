package shell

import (
	"strings"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// Tame leaves out what a terminal would act on, and what turns round how a text is read:
// an agent's words, and a server's, may hold what someone else wrote.
func Tame(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) && !unicode.Is(unicode.Bidi_Control, r) {
			return r
		}
		return -1
	}, s)
}

// Clean is a name on one line.
func Clean(s string) string { return strings.Join(strings.Fields(Tame(s)), " ") }

// with adds a part to a question, where the title has not all of it. The title quotes the
// text, which may have any name in it. So who gets it is in the title only where that ends
// with them: "Send it to Priya?"
func (a *Ask) with(what, text string) {
	text = strings.TrimSpace(Tame(text))
	there := what == "" && strings.Contains(a.Title, text) || what == "to" && strings.HasSuffix(a.Title, " "+text+"?")
	if text != "" && !there {
		a.Body = append(a.Body, Part{what, text})
	}
}

// WhoAnswers is whom they can talk to, and how: "Just talk, and Helper answers. Say
// “Coder” or “Research” first to turn to them, and “Helper” to come back."
func WhoAnswers(bots []agents.Bot) string {
	hears, names := "", []string(nil)
	for _, b := range bots {
		if b.Word == "" {
			hears = Clean(b.Agent)
		} else {
			names = append(names, "“"+Clean(b.Word)+"”")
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
