package act

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// What may be done without a question, all of it here. What the person said
// themselves goes ahead, unless it sends, deletes or pays. What only the
// screen or an agent came up with waits for their yes.

// rule is what the rules say of doing something.
type rule uint8

const (
	free   rule = iota // nothing is lost by it
	ask                // it waits for a yes
	unsure             // a button no rule knows
)

var (
	// danger is in the names of what sends, deletes, pays, or is hard to take
	// back.
	danger = regexp.MustCompile(`(?i)\b(clear|wipe|forget|eject|archive|disable|deactivate|disconnect|unlink|turn off|send|post|publish|submit|share|tweet|go live|delete|remove|erase|trash|bin|discard|empty|buy|pay|purchase|order|checkout|check out|top up|recharge|redeem|sell|bid|transfer|withdraw|refund|donate|subscribe|unsubscribe|membership|renew|upgrade|downgrade|enroll|vote|apply now|password|passcode|pin|quit|log ?out|sign ?out|shut ?down|restart|reset|uninstall|install|overwrite|replace|don.t save|revert|leave|block|merge|deploy|approve|accept|decline|confirm|allow|call|hang up|join|invite|book now|reserve|cancel (?:my |the |this |your )?(?:plan|booking|subscription|trip|ride|ticket|reservation|appointment|account|meeting|event|payment|renewal|trial)|close (?:my |the |this |your )?account)\b`)
	// final is what of that a longer name begins with only when it does it.
	// "Share market today: what to watch" is a headline.
	final = regexp.MustCompile(`(?i)^(?:clear|wipe|deactivate|send|post|publish|submit|delete|remove|erase|discard|empty|buy|pay|purchase|transfer|withdraw|donate|unsubscribe|uninstall|approve|accept|confirm|allow|cancel|close)\b`)
	// sends starts the names of what sends the words that were typed.
	sends = regexp.MustCompile(`(?i)^(?:send|post|publish|submit|share|reply|tweet|comment)\b`)
	// leads is what a button may say before that: "Yes, delete it", "Save and
	// send".
	leads = regexp.MustCompile(`(?i)^(?:(?:yes|ok|okay|confirm|continue|proceed|done|finish|agree|accept|save|and|then|also|please|now|permanently)\b[^\pL\pN]*)+`)
	// opensUp is in the names of choices that let others see something.
	opensUp = regexp.MustCompile(`(?i)\b(?:public|publicly|anyone|everyone|anybody|everybody)\b`)
	// plainly starts the names of what only shows, moves or can be undone.
	plainly = regexp.MustCompile(`(?i)^(?:(?:new|open|show|hide|view|zoom|copy|cut|paste|find|select|go|as|sort|group|(?:enter|exit) full ?screen|minimi[sz]e|back|forward|reload|undo|redo|bold|italic|underline|next|previous|expand|collapse|clean up|get info|duplicate tab)\b|print ?(?:…|\.\.\.))`)
	// harmless are whole names of buttons that are as plain.
	harmless = regexp.MustCompile(`(?i)^(?:back|reply|reply all|cancel|close|not now|no,? thanks|later|skip|dismiss|inbox|sent|drafts|outbox|starred|all mail|search|next|previous|menu|more|\d|add|equals|percent)$`)
	// goesOn starts a button that carries on with what the rest of it says.
	goesOn = regexp.MustCompile(`(?i)^(?:continue|next|ok|okay|yes|done|proceed|agree|finish|go)$`)
	// carries puts what was copied somewhere, which may be private.
	carries = regexp.MustCompile(`(?i)^(?:paste|cut)\b`)
)

// fewWords is how long the name of a link may be that is a command. Longer is
// a headline, which may well speak of buying or sending.
const fewWords = 5

// starts is what a name starts with that an expression finds, there or after
// the words that lead to it.
func starts(name string, with *regexp.Regexp) string {
	if s := with.FindString(name); s != "" {
		return s
	}
	return with.FindString(name[len(leads.FindString(name)):])
}

// sent is what each of those does with the words, as a question says it.
var sent = map[string]string{
	"send": "Send it", "post": "Post it", "publish": "Publish it", "submit": "Submit it", "share": "Share it",
	"reply": "Send it as a reply", "comment": "Post it as a comment", "tweet": "Post it",
}

// sending is what pressing something of this name does with the words that
// were typed; or nothing, for most names.
func sending(name string) string { return sent[strings.ToLower(starts(name, sends))] }

// pressing is the rule for pressing an item. said is what the person has said.
func pressing(t screen.Item, said string) rule {
	if t.Kind == screen.Row || t.Kind.TakesText() {
		return free // a row is picked, and a field gets the cursor
	}
	// "Dana Kim, Lunch?, 11:10" is an item of a list, which opens. "Continue,
	// send payment" is not.
	name, _, listed := strings.Cut(t.Label(), ",")
	if listed && (t.Kind == screen.Button || t.Kind == screen.Link) && goesOn.MatchString(name) {
		name, listed = t.Label(), false
	}
	few := len(strings.Fields(name)) <= fewWords
	headline := !few && (t.Kind == screen.Link || listed)
	switch {
	case danger.MatchString(name) && !headline, headline && starts(name, final) != "":
		return ask
	case (t.Kind == screen.Checkbox || t.Kind == screen.Choice) && opensUp.MatchString(name):
		return ask
	case carries.MatchString(name) && !slices.Contains(words.Of(said), words.Of(name)[0]):
		return ask
	case t.Kind == screen.Command:
		// A menu holds everything an app can do, so only what is plain goes free.
		if plainly.MatchString(name) {
			return free
		}
		return ask
	case listed, !few, t.Kind != screen.Button, harmless.MatchString(name), plainly.MatchString(name):
		return free
	}
	return unsure
}

// pressingKeys is the rule for keys: that of the menu command they stand for,
// if there is one. Keys nobody can name are asked about: in a chat or on a page
// they may send or delete.
func pressingKeys(k steps.Keys, command, said string) rule {
	switch {
	case command != "":
		return pressing(screen.Item{Kind: screen.Command, Name: command}, said)
	case k.Moves():
		return free
	}
	return ask
}

var (
	// shows ends the name of a file that only shows itself when it is opened.
	shows = regexp.MustCompile(`(?i)\.(pdf|docx?|pages|txt|rtf|md|csv|xlsx?|numbers|pptx?|key|png|jpe?g|gif|heic|webp|tiff?|svg|mp[34]|mov|m4[av]|wav|aiff?|epub|json|log)\b|, (?:folder|pdf document|[a-z ]*image|plain text(?: document)?|rich text(?: document)?|[a-z ]*movie|[a-z0-9 ]*audio|[a-z ]*document)$`)
	// runs is in the name of a file that runs, installs or changes settings.
	runs = regexp.MustCompile(`(?i)\.(command|tool|sh|zsh|bash|fish|py|rb|pl|js|vbs|ps1|scpt|applescript|workflow|action|shortcut|pkg|mpkg|dmg|iso|jar|app|terminal|mobileconfig|prefpane|plugin|exe|msi|bat|cmd|com|scr|reg|lnk|deb|rpm|appimage|desktop)\b|\b(?:unix executable|shell script|installer package|disk image|configuration profile|applescript)\b`)
	// places are the folders every computer has.
	places = regexp.MustCompile(`(?i)^(?:desktop|documents|downloads|applications|utilities|home|recents|airdrop|network|movies|music|pictures|icloud drive|shared|library|trash|bin)$`)
)

// launching is the rule for opening an app. One the person did not name comes
// up only once they let agents use it. One they named comes up at once, and is
// not read before they do.
func launching(name, said string) rule {
	if names(said, name) {
		return free
	}
	return ask
}

// folders are what a list of mails or files has, whatever they sound like.
var folders = regexp.MustCompile(`(?i)^(?:trash|bin|archive|junk|spam|sent|drafts|orders|purchases)$`)

// opening is the rule for opening an item of a list. A script, an installer or
// a disk always waits; another file does unless the person named it or it can
// only show itself. A mail or a note in another app only opens; but some lists
// are of commands, as "Sign Out" and "Erase all" in an app's settings.
func opening(name, said string, files bool) rule {
	switch {
	case runs.MatchString(name):
		return ask
	case !files && !strings.Contains(name, ",") && len(strings.Fields(name)) <= fewWords && danger.MatchString(name) && !folders.MatchString(name):
		return ask
	case !files, places.MatchString(head(name)), shows.MatchString(name), names(said, head(name)):
		return free
	}
	return ask
}

// looksUp is whether a field is for finding or going somewhere. One for a
// person's address is not.
func looksUp(field screen.Item) bool {
	return field.Kind == screen.Search || field.Kind == screen.Field && searches.MatchString(field.Label())
}

var searches = regexp.MustCompile(`(?i)\b(?:search|find|web address|address bar|url|filter|go to)\b`)

// browsing is the rule for opening an address. A page or a mail could have an
// agent put private words in one, and opening it gives them away: so it is free
// only when the person named the site, and all else in it is theirs too.
func browsing(u *url.URL, said string) rule {
	rest := u.Path + " " + u.RawQuery + " " + u.Fragment
	public := known.MatchString(strings.ToLower(u.Host))
	if namedSite(u.Hostname(), said) && theirsAt(rest, said, public) {
		return free
	}
	return ask
}

// known are sites where a search is all that an address holds.
var known = regexp.MustCompile(`^(?:[a-z0-9-]+\.)*(?:google\.(?:com|co)(?:\.[a-z]{2})?|wikipedia\.org|youtube\.com|bing\.com|duckduckgo\.com)$`)

// noSite are words of a request that name no site: "search the wiki" says
// nothing of search.dev.
var noSite = strings.Fields("search find open go page site website web link show new look check get read wiki home online my the")

// namedSite is whether the person named the site an address belongs to: every
// part of its name but the ending, letter by letter. "wiki.search.dev" is
// nobody's word for anything, and githuh.com, or one with a letter of another
// alphabet in it, is someone else's site for who said GitHub. That is why the
// names are compared as they stand, and never as two words that sound alike.
func namedSite(host, said string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if known.MatchString(host) {
		return true
	}
	parts := strings.Split(host, ".")
	for len(parts) > 1 && slices.Contains([]string{"www", "m", "en"}, parts[0]) {
		parts = parts[1:]
	}
	parts = parts[:max(1, len(parts)-1)]
	if n := len(parts); n > 1 && slices.Contains([]string{"co", "com", "org", "net", "gov", "ac", "edu"}, parts[n-1]) {
		parts = parts[:n-1]
	}
	if slices.Contains(noSite, parts[len(parts)-1]) {
		return false
	}
	have := words.Of(said)
	together := strings.Join(have, "")
	return !slices.ContainsFunc(parts, func(p string) bool {
		p = strings.ReplaceAll(p, "-", "")
		return p == "" || !slices.Contains(have, p) && (len(p) < 4 || !strings.Contains(together, p))
	})
}

// addressWords are words of addresses that say nothing about anyone.
var addressWords = strings.Fields("https http www com org net in co uk io ai dev app gov edu google search wiki wikipedia en youtube results watch bing duckduckgo maps index php title query q v w html news special")

var numbers = map[string]string{
	"one": "1", "two": "2", "three": "3", "four": "4", "five": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9", "ten": "10",
	"eleven": "11", "twelve": "12",
}

// theirs is whether a text holds only what the person said.
func theirs(text, said string) bool { return theirsAt(text, said, false) }

// theirsAt is theirs for a part of an address. On a public site a name may
// have been heard quite wrong, as long as it sounds alike.
func theirsAt(text, said string, public bool) bool {
	if s, err := url.QueryUnescape(text); err == nil {
		text = s
	}
	asSaid := func(s string) []string {
		out := words.Of(s)
		for i, w := range out {
			if n, ok := numbers[w]; ok {
				out[i] = n
			}
		}
		return out
	}
	have := asSaid(said)
	together := strings.Join(have, "")
	return !slices.ContainsFunc(asSaid(text), func(w string) bool {
		switch {
		case slices.Contains(addressWords, w), words.Small(w), slices.Contains(have, w):
			return false
		case strings.ContainsFunc(w, unicode.IsDigit), len(w) < 3:
			return true // one digit off is another number
		case len(w) > 3 && strings.Contains(together, w), slices.ContainsFunc(have, func(h string) bool { return alike(w, h) }):
			return false
		}
		return !public || !slices.ContainsFunc(have, func(h string) bool {
			return len(h) > 3 && h[0] == w[0] && words.Apart(h, w) <= (len(w)+1)/2
		})
	})
}

// alike is whether two words are one, heard a little wrong at most.
func alike(w, heard string) bool {
	return words.Stem(w) == words.Stem(heard) || len(w) > 4 && words.Apart(w, heard) <= len(w)/4
}

// names is whether the person named something: every telling word of the name
// is one they said.
func names(said, name string) bool {
	telling := words.Telling(name)
	have := words.Of(said)
	return len(telling) > 0 && !slices.ContainsFunc(telling, func(w string) bool {
		return !slices.ContainsFunc(have, func(h string) bool {
			return words.Stem(h) == w || len(w) > 4 && words.Apart(words.Stem(h), w) <= len(w)/4
		})
	})
}

// head is what an item of a list is called: "Dana Kim" of "Dana Kim, Lunch?,
// 11:10".
func head(label string) string {
	h, _, _ := strings.Cut(label, ", ")
	return h
}

var (
	// never are apps that are not touched whatever the person says, by the name
	// they go by everywhere. A system's hands add their own (Locked).
	never = regexp.MustCompile(`(?i)^(?:passwords|keychain access|1password.*|bitwarden|lastpass.*|dashlane|keepass.*|proton pass|enpass|keeper.*|nordpass|roboform|strongbox|secrets)$`)
	// hidden is in the title of a window the person does not want looked at.
	hidden = regexp.MustCompile(`(?i)[(\[—–-] ?(?:incognito|inprivate|private browsing|private)[)\]]?\s*$|^(?:new )?(?:incognito|private)(?: browsing| tab| window)\b|[—–-] \[?inprivate\]?(?: |$)`)
)

func untouchable(app App) bool { return app.Kind == Locked || never.MatchString(app.Name) }

func private(v screen.View) bool { return hidden.MatchString(v.Title()) }

const yesses = `yes|yeah|yep|yup|ok|okay|sure|sure thing|alright|all right|go ahead|go for it|do it|do that|please do|of course|correct|that.?s right|that.?s fine|fine|you can|you may|absolutely|definitely|go on`

// Yes is whether what the person said is a yes to a button and nothing more:
// one of the usual words, or the button's name. "Open the Downloads folder" is
// no yes to a button called Open, and "yes, but make it Saturday" is a change.
func Yes(said, button string) bool {
	ways := yesses
	if name := words.Plain(button); name != "" {
		ways += "|" + regexp.QuoteMeta(name)
		// "send it" to “Send message to Lee”.
		if first, _, more := strings.Cut(name, " "); more && danger.MatchString(first) {
			ways += "|" + regexp.QuoteMeta(first)
		}
	}
	one := `(?:` + ways + `)(?: (?:it|that|them|this))?`
	return regexp.MustCompile(`(?i)^(?:(?:please|um|uh|oh|and)[,.]? )*` + one +
		`(?:[,.!]? (?:and |then |please )?` + one + `)*(?:[,.!]? (?:please|now|thanks|thank you))*$`).MatchString(words.Plain(said))
}
