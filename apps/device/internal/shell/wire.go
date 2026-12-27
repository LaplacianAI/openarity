package shell

import (
	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// Shows is all that is on show, each time whole: whoever draws it needs nothing that was
// before.
type Shows struct {
	// Linked is the team this computer is linked to; none where it is to nobody. Then
	// Browser is that they are to say yes in their browser, Page the page for that where
	// none opened, and Why what went wrong.
	Linked  *Linked `json:"linked,omitempty"`
	Browser bool    `json:"browser,omitempty"`
	Page    string  `json:"page,omitempty"`
	Why     string  `json:"why,omitempty"`

	// Voice is how it stands with what they say aloud; none where nothing hears them here.
	Voice *Voice `json:"voice,omitempty"`

	// Coming is the small models on their way to this computer; none once they are there.
	Coming *Coming `json:"coming,omitempty"`

	Lost    bool `json:"lost,omitempty"` // the team's server is not there for now
	Allowed bool `json:"allowed"`        // the system lets this app work others
	May     bool `json:"may"`            // and they let agents use this computer
	Busy    bool `json:"busy,omitempty"` // an agent is at work

	// Talk is what was said and done since they spoke last, the oldest first.
	Talk []Entry `json:"talk"`
	// Ask is what they are asked, and Kept what they said that reached nobody.
	Ask  *Ask   `json:"ask,omitempty"`
	Kept string `json:"kept,omitempty"`
	Apps []App  `json:"apps"` // those they were asked about, by name
}

// Coming is how many small models are on their way to this computer, and how much of them
// is here, in megabytes. Waits is that the network is away for now. With Why nothing is:
// one did not come, and Without is how it goes on.
type Coming struct {
	Many    int    `json:"many"`
	Got     int64  `json:"got"`
	Of      int64  `json:"of"`
	Waits   bool   `json:"waits,omitempty"`
	Why     string `json:"why,omitempty"`
	Without string `json:"without,omitempty"`
}

// Voice is whether it hears them, and else it is muted, whether they talk at the moment,
// and what was heard of that so far. Comes is that what it hears with is on its way still.
type Voice struct {
	On    bool   `json:"on"`
	Comes bool   `json:"comes,omitempty"`
	Talks bool   `json:"talks,omitempty"`
	Words string `json:"words,omitempty"`
}

// Linked is a team, and who is known there.
type Linked struct {
	Server  string `json:"server"`
	Team    string `json:"team"`
	Person  string `json:"person,omitempty"`
	Answers string `json:"answers,omitempty"` // who answers them, and how they turn to others
}

// Kind is what an Entry is.
type Kind string

const (
	Said  Kind = "said"  // by them
	Agent Kind = "agent" // by an agent, who may write on
	Now   Kind = "now"   // a step that an agent does this moment
	Step  Kind = "step"  // one that is done
	Note  Kind = "note"  // from this app itself
)

// Entry is one thing that was said or done. It goes by its number, which stays, and a
// later one has a higher one, also where this app was started again in between.
type Entry struct {
	ID    int    `json:"id"`
	Kind  Kind   `json:"kind"`
	Who   string `json:"who,omitempty"` // the agent
	In    string `json:"in,omitempty"`  // the app a step is in
	Title string `json:"title,omitempty"`
	Text  string `json:"text"`
	MS    int64  `json:"ms,omitempty"` // how long a step took
	// Do is what a note offers to do (Does.Do), and Of the app that is for.
	Do string `json:"do,omitempty"`
	Of string `json:"of,omitempty"`
}

// Ask is a question. Its number is another one each time that something in it changes.
type Ask struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	// Body is all that goes along with a yes, a part each, where the title has not all of
	// it. What has a name comes first, so that no text can hide it or pass for it. Small is
	// what else there is to say.
	Body  []Part `json:"body,omitempty"`
	Small string `json:"small,omitempty"`
	Yes   string `json:"yes"`
	No    string `json:"no"`
	App   string `json:"app,omitempty"`   // the app that it asks leave for
	Again bool   `json:"again,omitempty"` // it changed while they thought
	// Ring is where on the screen the button is that it is about, from the top left.
	Ring *Box `json:"ring,omitempty"`
}

// Part is some of what goes along.
type Part struct {
	What string `json:"what,omitempty"` // "to", "file", "also"; none for the text itself
	Text string `json:"text"`
}

// Box is a place on the screen, in points from its top left.
type Box struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

func ringOf(it screen.Item) *Box {
	if it.W < 1 || it.H < 1 {
		return nil
	}
	return &Box{it.X, it.Y, it.W, it.H}
}

// App is an app that they were asked about.
type App struct {
	Name  string `json:"name"`
	May   bool   `json:"may"`
	Since string `json:"since"` // the day they said so: "2026-12-24"
}

// Does is something they did.
type Does struct {
	Do   string `json:"do"`
	Text string `json:"text,omitempty"`
	Yes  bool   `json:"yes,omitempty"`
	// Ask is the question that was on show as they pressed or began to type, by its number,
	// and MS how long it had been by then.
	Ask int   `json:"ask,omitempty"`
	MS  int64 `json:"ms,omitempty"`
}

// What they can do.
const (
	DoSay    = "say"    // Text, which may be the answer to Ask
	DoAnswer = "answer" // Yes or no to Ask, by a button
	DoAgain  = "again"  // what is Kept is said again
	DoStop   = "stop"   // all that agents do here is over
	DoLink   = "link"   // this computer, to the server Text
	DoUnlink = "unlink"
	DoForget = "forget" // the link, though the server cannot be told
	DoAllow  = "allow"  // they are shown where the system lets this app work others
	DoMay    = "may"    // agents may use this computer, or not
	DoApp    = "app"    // agents may use the app Text, or not
	DoHear   = "hear"   // it hears them, or is muted
	DoMic    = "mic"    // they are shown where the system lets this app hear them
)

// asks is a question as it is shown.
func asks(q act.Question) *Ask {
	a := &Ask{Title: Tame(q.Text), Yes: Clean(q.Yes), No: "No", Ring: ringOf(q.Item)}
	a.with("to", q.To)
	for _, f := range q.Files {
		a.with("file", f)
	}
	for _, set := range q.Set {
		a.with("also", set)
	}
	a.with("", q.Holds)
	return a
}
