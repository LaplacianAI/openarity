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

// App is what they call an app that they want opened, where they say nothing more than that, or
// none. "Open the pricing page" names no app, and "open the Slack app" does.
func App(said string) string {
	is := launching.FindStringSubmatch(words.Plain(said))
	if is == nil || is[3] == "" && is[1] != "" {
		return ""
	}
	return is[2]
}

// Opened is what they call something that they had opened, whatever that is, or none.
func Opened(said string) string {
	if is := launching.FindStringSubmatch(words.Plain(said)); is != nil {
		return is[2]
	}
	return ""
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

// least is how many words tell enough of a wish to begin on it, whatever it is, once they went on after
// a pause, and enough where they talk without one.
const (
	least  = 3
	enough = 6
)

// weighty are words of what may not be turned round, or is not to be at all. Those wait for the end.
var weighty = regexp.MustCompile(`(?i)\b(?:do not|don['’]?t|can['’]?t|won['’]?t|never|not|no|without|unless|instead|only|just|e?mail|ping|reply|approve|accept|merge|trash|wipe|drop|revoke|draft|send|tell|say|text|message|post|publish|share|forward|submit|sign|delete|remove|erase|clear|cancel|close|quit|pay|buy|order|book|transfer|donate|subscribe|move|rename|replace)\b`)

// GoesOn is whether an agent may begin on these words, as more came after them: enough of them, or some
// that they paused after. It is told that they go on, and does what is sure: to open, to go somewhere, to
// search. Not where they are in the middle of a name, nor on what cannot be turned round. Whoever said all
// they had to say is no case of it: then the whole goes out, with nothing to wait for.
func GoesOn(said string, paused bool) bool {
	if Quickly(said) != None {
		return false
	}
	all := strings.Fields(strings.ToLower(words.Plain(said)))
	if len(all) == 0 {
		return false
	}
	last := all[len(all)-1]
	return (len(all) >= enough || paused && len(all) >= least) && !weighty.MatchString(said) && !slices.Contains(hang, last) && !slices.Contains(turns, last)
}

// Begins is whether an agent may begin on the first words of what they still say as soon as they pause:
// they name what to open or whom to answer, and nothing more. "Open a ticket" makes something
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
