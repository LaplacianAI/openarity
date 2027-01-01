package shell

import (
	"cmp"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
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

	// Models is who does the smaller jobs, which they may choose.
	Models *Models `json:"models,omitempty"`

	Lost    bool `json:"lost,omitempty"` // the team's server is not there for now
	Allowed bool `json:"allowed"`        // the system lets this app work others
	May     bool `json:"may"`            // and they let agents use this computer
	Busy    bool `json:"busy,omitempty"` // an agent is at work

	// Talk is what was said and done since they spoke last, the oldest first.
	Talk []Entry `json:"talk"`
	// Behind is what goes on behind their agents meanwhile.
	Behind []Behind `json:"behind,omitempty"`
	Right  *Right   `json:"right,omitempty"`
	// Ask is what they are asked, and Kept what they said that reached nobody.
	Ask  *Ask   `json:"ask,omitempty"`
	Kept string `json:"kept,omitempty"`
	Apps []App  `json:"apps"` // those they were asked about, by name
	// Homes are the places that open by themselves, those they were at last first.
	Homes []Home `json:"homes,omitempty"`
	Asks  Asks   `json:"asks"` // how much they are asked
	// Hour is how much of the screen is kept; none where nothing can be.
	Hour *Hour `json:"hour,omitempty"`
	// Alone is what is watched here and begins at a time; none until that is known.
	Alone *Alone `json:"alone,omitempty"`
	// Left is that they quit the app, and what comes of that; none while it is open.
	Left Left `json:"left,omitempty"`

	// Aim is where their mouse does something just now, and Waits that they have it.
	Aim   *Aim   `json:"aim,omitempty"`
	Waits *Waits `json:"waits,omitempty"`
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

// Known is a name they want to be written right, the day they put it right, if they did, and how
// often it was written so where something that sounds the same was heard.
type Known struct {
	Name  string `json:"name"`
	Fixed string `json:"fixed,omitempty"`
	Times int    `json:"times,omitempty"`
}

// Right is that they put right what was heard, the entry Of, and the Names that are new in it so far.
type Right struct {
	Of    string   `json:"of"`
	Names []string `json:"names,omitempty"`
}

// Models is who hears them, who makes the small decisions, and who reads answers out.
type Models struct {
	Hears   *Work `json:"hears,omitempty"` // none where there is no microphone
	Decides Work  `json:"decides"`
	Says    *Work `json:"says,omitempty"`  // who reads answers out; none where nothing can be heard
	Reads   bool  `json:"reads,omitempty"` // and whether anybody does
	// Speaks is what they speak of Languages, by its codes: what they speak most, and what
	// they mix it with.
	Speaks    []string          `json:"speaks"`
	Languages []speech.Language `json:"languages"`
	Names     bool              `json:"names"` // names go to one that hears them elsewhere: their own, their agents', those in the window
	// Known are the names they want to be written right, that which came up last first, and Unknown
	// is why the last one they added is not among them.
	Known   []Known `json:"known,omitempty"`
	Unknown string  `json:"unknown,omitempty"`
	// Spells is that names are written as they stand there also where they were heard otherwise.
	Spells bool `json:"spells"`
	Try    *Try `json:"try,omitempty"`
	// Shelf is whether they can get models from Hugging Face, and Look what they look for there.
	Shelf bool  `json:"shelf,omitempty"`
	Look  *Look `json:"look,omitempty"`
}

// Work is one of these jobs: By of Who does it, by its Model where they chose one, and took
// MS for it the last time. Why is why it does not just now.
type Work struct {
	By    string `json:"by"`
	Model string `json:"model,omitempty"`
	MS    int64  `json:"ms,omitempty"`
	Why   string `json:"why,omitempty"`
	Who   []Who  `json:"who"`
}

// Who is somebody who can do a job. One that is not Here gets to know what it is asked
// about.
type Who struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Says string `json:"says"` // what there is to say of it
	Here bool   `json:"here,omitempty"`
	// Of is which model of this computer it is (Work.Model), and with none the one that comes
	// with this app. Gets is that they may get it, Comes that they did and not all of it is
	// there yet, Failed why that does not go on, as Says has it, and Page where they can read
	// about it.
	Of     string `json:"of,omitempty"`
	Gets   bool   `json:"gets,omitempty"`
	Comes  bool   `json:"comes,omitempty"`
	Failed bool   `json:"failed,omitempty"`
	Page   string `json:"page,omitempty"`
	// Licence is that of one which they may get, as Hugging Face calls it.
	Licence string `json:"licence,omitempty"`
	// Models are those of its own that do this job, the usual one first, and Others what else
	// it has: nobody says what these do. They may also name one that is in neither.
	Models []string `json:"models,omitempty"`
	Others []string `json:"others,omitempty"`
	// Voices are those that one speaks with who reads answers out, as far as it tells. One of
	// them, or any other, is named after the model, with a blank between; with none it takes a
	// usual one. Voiced is that each of its models is a voice, and has none beside it.
	Voices []AVoice `json:"voices,omitempty"`
	Voiced bool     `json:"voiced,omitempty"`
	// Key is that one is kept for it, and Last its last letters. Wants is what else it has to
	// know, and Where what it is. At is that this is where it is, and that it may want no key.
	Key   bool   `json:"key,omitempty"`
	Last  string `json:"last,omitempty"`
	Wants string `json:"wants,omitempty"`
	Where string `json:"where,omitempty"`
	At    bool   `json:"at,omitempty"`
}

// Look is what they look for on Hugging Face, by its Text and to do the job For, and what came
// of it. Of is the model that they may get then, as Who has it: what it Does, its Size, its
// Licence, whether that is for use at Home alone, and the Page where they can read about it.
// Files are all of its files that run here. Where they named no model, Names are some that may
// run, and With the words that these were found by, if not by all. Why is why there is none, and
// Unknown that nobody knows whether it runs: it was not found, or nobody could be asked.
type Look struct {
	For     string   `json:"for"`
	Text    string   `json:"text"`
	Went    Went     `json:"went"` // on, well or not
	Why     string   `json:"why,omitempty"`
	Unknown bool     `json:"unknown,omitempty"`
	Names   []string `json:"names,omitempty"`
	With    string   `json:"with,omitempty"`
	Of      string   `json:"of,omitempty"`
	Does    string   `json:"does,omitempty"`
	Size    string   `json:"size,omitempty"`
	Licence string   `json:"licence,omitempty"`
	Home    bool     `json:"home,omitempty"`
	Page    string   `json:"page,omitempty"`
	Files   []AFile  `json:"files,omitempty"`
}

// AFile is one file of a model.
type AFile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size string `json:"size"`
}

// AVoice is a voice, and what people call it. Of is the model that it speaks by, and with none
// it does by any.
type AVoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Of   string `json:"of,omitempty"`
}

// Went is how a try went.
type Went string

const (
	WentOn      Went = "on"      // it goes on
	WentListens Went = "listens" // and they are to say something
	WentSpeaks  Went = "speaks"  // and they are to listen
	WentWell    Went = "well"
	WentLate    Went = "late" // well, and too late to be of much use
	WentNot     Went = "not"
)

// Try is somebody who does a job For once, before they choose who does it. Title is what
// came of it, and Text in which time, or why nothing did.
type Try struct {
	For   string `json:"for"`
	By    string `json:"by"`
	Model string `json:"model,omitempty"`
	Went  Went   `json:"went"`
	Title string `json:"title,omitempty"`
	Text  string `json:"text,omitempty"`
	Do    string `json:"do,omitempty"` // as in Entry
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
	// Do is what a note offers to do (Does.Do), and Of the app that is for, or the job.
	Do string `json:"do,omitempty"`
	Of string `json:"of,omitempty"`
	// Aloud is that it is read out to them, or, of what was Said, that it was heard.
	Aloud bool `json:"aloud,omitempty"`
	// Mends are the names in it, or in Of where that is to be sent, that are written as they write them,
	// and were heard otherwise.
	Mends []understand.Mend `json:"mends,omitempty"`
}

// Behind is a tool of an agent Who hears them while it is at work, in words. It goes by its id,
// and is at work Since then, in milliseconds as computers count them.
type Behind struct {
	ID    string `json:"id"`
	Who   string `json:"who,omitempty"`
	Text  string `json:"text"`
	Since int64  `json:"since"`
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
	Later string `json:"later,omitempty"` // a third button, where it can wait
	App   string `json:"app,omitempty"`   // the app that it asks leave for
	Again bool   `json:"again,omitempty"` // it changed while they thought
	// Ring is where on the screen the button is that it is about, from the top left.
	Ring *Box `json:"ring,omitempty"`
	// Spot is a picture of what it is about, a JPEG, where it is known by that alone.
	Spot []byte `json:"spot,omitempty"`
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
	// Sees is whether agents may see its window, as a picture, and Seen that they needed to.
	Sees bool `json:"sees,omitempty"`
	Seen bool `json:"seen,omitempty"`
}

// Home is a place that they were at, which opens by itself as they ask for the like of what they
// Said then: what it Is. It goes by its id.
type Home struct {
	ID   string   `json:"id"`
	Is   string   `json:"is"`
	Said []string `json:"said"`
}

// Asks is by which Way they are asked, and Until when, in milliseconds as computers count them, if
// that ends by itself.
type Asks struct {
	Way   Way   `json:"way"`
	Until int64 `json:"until,omitempty"`
}

// Hour is how many Minutes of what was on the screen are kept, on this computer alone. 0 is none. Moments
// is that agents are told what came and went between two looks, from that.
type Hour struct {
	Minutes int  `json:"minutes"`
	Moments bool `json:"moments"`
}

// Does is something they did.
type Does struct {
	Do   string `json:"do"`
	Text string `json:"text,omitempty"`
	Yes  bool   `json:"yes,omitempty"`
	// Later is the third button of Ask.
	Later bool `json:"later,omitempty"`
	// Ask is the question that was on show as they pressed or began to type, by its number,
	// and MS how long it had been by then.
	Ask int   `json:"ask,omitempty"`
	MS  int64 `json:"ms,omitempty"`
	// By is who it is about of those who do the smaller jobs (Who.ID), For which of these
	// jobs, and Key what opens it. By is a place too (Home.ID), and what was set (Set.ID).
	By  string      `json:"by,omitempty"`
	For string      `json:"for,omitempty"`
	Key keys.Secret `json:"key,omitempty"`
	// Names are those in Text that whoever listens is to know from now on.
	Names []string `json:"names,omitempty"`

	ready *session.Ready    // the window read as they began to say it aloud, or none
	mends []understand.Mend // the names in Text that were heard otherwise
}

// What they can do.
const (
	DoSay    = "say"    // Text, which may be the answer to Ask
	DoAnswer = "answer" // Yes or no to Ask, by a button
	DoAgain  = "again"  // what is Kept is said again
	DoStop   = "stop"   // what goes on behind an agent by the id Text (Behind.ID) is over, or with none all that agents do here
	DoLink   = "link"   // this computer, to the server Text
	DoUnlink = "unlink"
	DoForget = "forget" // the link, though the server cannot be told
	DoTold   = "told"   // they put away what they are told once, which stays until then
	DoAllow  = "allow"  // they are shown where the system lets this app work others
	DoMay    = "may"    // agents may use this computer, or not
	DoApp    = "app"    // agents may use the app Text, or not
	DoSees   = "sees"   // agents may see the window of the app Text, or not
	// DoHome is that the place By is the app Text from now on, or, with none, is forgotten.
	DoHome = "home"
	// DoAsks is that they are asked by the way Text from now on. Yes is for good, where that is full.
	DoAsks = "asks"
	// DoKeeps is that so many minutes of the screen are kept as Text says, and DoForgets that all
	// of it is forgotten.
	DoKeeps   = "keeps"
	DoForgets = "forgets"
	DoMoments = "moments" // agents are told what came and went between two looks, or are not
	DoWatches = "watches" // what is watched by the id By goes on, or is off
	DoBegins  = "begins"  // and so with what begins at a time
	DoAfter   = "after"   // both go on after they quit the app, or do not
	DoLeave   = "leave"   // they quit the app, and what they wait for may go on (Shows.Left)
	DoBack    = "back"    // they opened it again
	DoHear    = "hear"    // it hears them, or is muted
	// DoPictures shows them where the system lets this app take pictures.
	DoPictures = "pictures"
	DoMic      = "mic" // they are shown where the system lets this app hear them

	DoPick  = "pick"  // By does a job from now on, by its model Text
	DoTry   = "try"   // By does it once, or, with no Yes, need not any more
	DoHas   = "has"   // they look at which models By has
	DoKey   = "key"   // Key opens By. With none the one that is kept is taken away
	DoWhere = "where" // By has to know Text as well (Who.Wants)
	DoSpeak = "speak" // they speak the languages Text, by their codes
	DoNames = "names" // names go to one that hears them elsewhere: their own, their agents', those in the window, or do not
	DoRead  = "read"  // answers are read out, or are not
	DoKnow  = "know"  // whoever listens is to know the name Text, or not any more
	DoSpell = "spell" // names are written as they write them, where they were heard otherwise, or are not
	// DoRight is that the entry By was heard wrong, and they meant Text. With no Yes they still
	// write that.
	DoRight = "right"
	DoHush  = "hush" // the one that is read out is not to go on

	DoLook = "look" // they look for a model Text on Hugging Face, to do the job For, or for none any more
	DoGet  = "get"  // the model Text (Who.Of) is to come
	DoDrop = "drop" // and to go again
)

// asks is a question as it is shown.
func asks(q act.Question) *Ask {
	a := &Ask{Title: Tame(q.Text), Yes: Clean(q.Yes), No: cmp.Or(Clean(q.No), "No"), Later: Clean(q.Later), Ring: ringOf(q.Item)}
	a.with("to", q.To)
	for _, f := range q.Files {
		a.with("file", f)
	}
	for _, set := range q.Set {
		a.with("also", set)
	}
	a.with("", q.Holds)
	if a.Spot = q.Spot; len(q.Spot) > 0 {
		a.Small = "It is known by this picture alone, and may send, delete or pay for something."
	}
	return a
}
