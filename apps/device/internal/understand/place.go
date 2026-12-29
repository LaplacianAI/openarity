package understand

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Place is where on their computer something begins that they ask for, by a name of its own.
type Place string

// Nowhere is that nothing is to be opened for it, as far as anyone can tell: it is about the window
// in front, for later, for another agent, or only talk.
const (
	Nowhere  Place = ""
	Mail     Place = "mail"
	Calendar Place = "calendar"
	Chat     Place = "chat"
	Files    Place = "files"
	Web      Place = "web"
)

// place is one of them as it is told from the others.
type place struct {
	is     Place
	named  *regexp.Regexp // the words that name it
	theirs string         // what they call theirs
	means  string         // what somebody says who wants it, with examples
}

// places are all there are. Another one is an entry here, and sentences to try it by
// (testdata/places.jsonl).
var places = []place{
	{Mail, called(`e-?mails?|e-?mailed|mails?|inbox|gmail|outlook`), "mail", "asks to read, find, answer, send or write an e-mail. For example: Any new mail? Write to the landlord by mail."},
	{Calendar, called(`calendar|meetings?|appointments?|standup|o'?clock`), "calendar", "asks about their meetings, free time or appointments. For example: Am I free on Monday? Cancel my two o'clock."},
	{Chat, called(`slack|whatsapp|teams|channel|telegram`), "chat app", "asks to read or send a chat message. For example: Tell Ann on Slack that I am late. What is new in the channel?"},
	{Files, called(`folders?|downloads?|downloaded|pdf|desktop|spreadsheet|files?`), "files", "asks for a file, a folder, a download or a document they have. For example: Where is the contract PDF?"},
	{Web, called(`search for|look up|google|youtube|flights?|\w+\.com|website|book a`), "browser", "asks to search, look up, compare, book, buy or open a site. For example: Find a cheap flight. Open YouTube."},
}

func called(all string) *regexp.Regexp { return regexp.MustCompile(`(?i)\b(?:` + all + `)\b`) }

var (
	// later is what is for another time, or for each time.
	later = called(`every|remind|reminders?|remember|each (?:day|morning|evening|week|hour)`)
	// hands is how people begin who have somebody else do it, up to who that is.
	hands = regexp.MustCompile(`(?i)^` + lead + `(?:ask|tell|have|let|get|give) (?:the |my |our )?`)
)

const (
	// goesTo is how likely it has to be that something begins at a place, for that to be opened:
	// 55 of 87 that should did so then, and 1 of these wrongly (TestWhereItBegins).
	goesTo = .6
	// placeIn is how long the model has. What it said nothing of in time is for an agent alone.
	placeIn = 900 * time.Millisecond

	opens, elsewise = "open", "nowhere"
)

// Places tells where on their computer something begins that they say.
type Places struct {
	Model Model // or none, and then nobody can tell
	// Agents are whom they can turn to, by name: what is for one of them is no wish to open
	// something here. There may be none.
	Agents func() []string
}

// Of is the place where something begins that they said, or Nowhere, which it is also where nobody
// is sure. A word may name the place, and then the model says yes or no to that. Else it is asked
// which one it is.
func (p Places) Of(ctx context.Context, said string) Place {
	plain := words.Plain(said)
	if p.Model == nil || plain == "" || Quickly(said) != None || later.MatchString(plain) || p.others(plain) {
		return Nowhere
	}
	if c, is := p.Model.(comes); is && !c.There() {
		return Nowhere
	}
	ctx, done := context.WithTimeout(ctx, placeIn)
	defer done()
	if at := slices.IndexFunc(places, func(p place) bool { return p.named.MatchString(plain) }); at >= 0 {
		if likely, err := p.Model.Ask(ctx, Facts{{"said", said}}, opensIt(places[at].theirs)); err == nil && likely[opens] >= goesTo {
			return places[at].is
		}
		return Nowhere
	}
	if Points(said) { // at the window in front
		return Nowhere
	}
	likely, err := p.Model.Ask(ctx, Facts{
		{"what they have", "a mailbox, a calendar, Slack, files, a browser"},
		{"agents of the team", strings.Join(p.agents(), ", ")},
		{"in front of them", "a window"},
		{"they say", said},
	}, whichPlace)
	if err != nil {
		return Nowhere
	}
	for _, one := range places {
		if likely[string(one.is)] >= goesTo {
			return one.is
		}
	}
	return Nowhere
}

func (p Places) agents() []string {
	if p.Agents == nil {
		return nil
	}
	return p.Agents()
}

// others is whether somebody else is to do it: "tell Coder to fix the mail server".
func (p Places) others(plain string) bool {
	at := hands.FindStringIndex(plain)
	if at == nil {
		return false
	}
	return slices.ContainsFunc(p.agents(), func(name string) bool {
		name = words.Plain(name)
		rest, is := strings.CutPrefix(strings.ToLower(plain[at[1]:]), strings.ToLower(name))
		return name != "" && is && (rest == "" || rest[0] == ' ' || rest[0] == ',')
	})
}

// opensIt is whether something that names a place begins there.
func opensIt(theirs string) Question {
	return Question{Text: "What does the assistant do first?", Answers: Facts{
		{opens, "open their " + theirs + " and look there"},
		{"later", "make a reminder or something that is repeated"},
		{"other", "work or a question that does not need their own " + theirs},
	}}
}

// whichPlace is which of them it is.
var whichPlace = Question{Text: "What does this person want from the assistant on their computer?", Answers: func() (all Facts) {
	for _, p := range places {
		all = append(all, Fact{string(p.is), p.means})
	}
	return append(all,
		Fact{"here", "is about what they look at now: this, it, the page, a button, the text. For example: Make it bigger. What does this say?"},
		Fact{elsewise, "asks for a reminder, a repeated job, work by another agent, or knowledge, or is only talk. For example: Every Monday send me the news. How are you?"},
	)
}()}
