package understand

import (
	"regexp"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// opening is what names a thing to open, or somebody to answer, up to that name. What tells
// somebody something, sends or deletes is none: whoever still talks may turn it round.
var opening = regexp.MustCompile(`(?i)^` + lead + `(?:` +
	`open(?: up)?|go (?:back )?to|switch to|bring up|pull up|take me to|show me|find(?: me)?|look (?:up|for)|search for|read(?: me)?` +
	`|(?:reply|respond|answer|write back|get back)(?: to)?|write (?:a (?:mail|message|reply) )?to` + `) `)

var (
	// turns are words with which something else begins, and hang those after which more has
	// to come.
	turns = []string{"that", "and", "or", "but", "if", "when", "because", "so", "then", "saying", "say", "tell", "with", "about", "out", "how", "what", "why", "who", "whether", "where", "not"}
	hang  = []string{"the", "a", "an", "my", "our", "your", "his", "her", "their", "this", "these", "those", "to", "of", "from", "in", "on", "at", "for", "by", "me", "uh", "um", "er", "new", "last", "next", "first", "second", "latest"}
)

// launching is how people have an app opened and nothing more, with what they call it.
var launching = regexp.MustCompile(`(?i)^` + lead + `(?:open(?: up)?|launch|start(?: up)?|switch to) (?:(the|my|a|an) )?(.+?)( app)?(?: (?:for me|now|please|again))*$`)

// ofTheirs is what people call something of theirs, and an app may be called so as well: that is
// for whoever knows where it is.
var ofTheirs = regexp.MustCompile(`(?i)^(?:e-?mails?|mails?|inbox|calendar|messages|chat|browser)$`)

// App is what they call an app that they want opened, where they say nothing more than that, or
// none. "Open the pricing page" names no app, and "open the Slack app" does.
func App(said string) string {
	is := launching.FindStringSubmatch(words.Plain(said))
	if is == nil || is[3] == "" && (is[1] != "" || ofTheirs.MatchString(is[2])) {
		return ""
	}
	return is[2]
}

// Rest is what the whole has after its first words, and whether it begins with them. An
// ear may hear them otherwise once it has heard more.
func Rest(first, whole string) (rest string, same bool) {
	a, b := strings.Fields(first), strings.Fields(whole)
	if len(a) > len(b) {
		return "", false
	}
	for i := range a {
		if !strings.EqualFold(words.Plain(a[i]), words.Plain(b[i])) {
			return "", false
		}
	}
	return strings.Join(b[len(a):], " "), true
}

// most is how many words a name has.
const most = 8

// Begins is whether an agent may begin on the first words of what they still say: they
// name what to open or whom to answer, and nothing more. "Open a ticket" makes something
// new, and is none. Nor is what is done here with no agent: "go to sleep" (Quickly).
func Begins(said string) bool {
	plain := words.Plain(said)
	at := opening.FindStringIndex(plain)
	if at == nil || Quickly(said) != None {
		return false
	}
	name := strings.Fields(strings.ToLower(plain[at[1]:]))
	return len(name) > 0 && len(name) <= most && name[0] != "a" && name[0] != "an" && !slices.Contains(hang, name[len(name)-1]) &&
		!slices.ContainsFunc(name, func(w string) bool { return slices.Contains(turns, w) })
}
