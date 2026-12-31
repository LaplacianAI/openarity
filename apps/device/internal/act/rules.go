package act

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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
	danger = regexp.MustCompile(`(?i)\b(clear|wipe|forget|eject|archive|disable|deactivate|disconnect|unlink|turn off|send|post|publish|submit|share|tweet|go live|delete|remove|erase|trash|bin|discard|empty|buy|pay|purchase|order|checkout|check out|top up|recharge|redeem|sell|bid|transfer|withdraw|refund|donate|charge|wire|authori[sz]e|subscribe|unsubscribe|membership|renew|upgrade|downgrade|enroll|vote|apply now|password|passcode|pin|quit|(?:log|sign)(?: me)? ?out|shut ?down|restart|reset|uninstall|install|overwrite|replace|don.t save|revert|leave|block|merge|deploy|approve|accept|decline|confirm|allow|call|hang up|join|invite|book now|reserve|(?:cancel|end) (?:my |the |this |your )?(?:plan|booking|subscription|trip|ride|ticket|reservation|appointment|account|meeting|event|payment|renewal|trial)|close (?:my |the |this |your )?account)\b`)
	// final is what of that a longer name begins with only when it does it.
	// "Share market today: what to watch" is a headline.
	final = regexp.MustCompile(`(?i)^(?:clear|wipe|deactivate|send|post|publish|submit|delete|remove|erase|discard|empty|buy|pay|purchase|charge|transfer|withdraw|donate|unsubscribe|uninstall|approve|accept|confirm|allow|cancel|close|reset|restart|shut ?down|(?:log|sign)(?: me)? ?out|end (?:my |the |this |your )?(?:plan|subscription|membership|trial))\b`)
	// sends starts the names of what sends the words that were typed, and
	// sendsToo is in those of what does it in its own way: "Schedule send". Not
	// so with a word of unsends: "Undo send".
	sends    = regexp.MustCompile(`(?i)^(?:send|post|publish|submit|share|reply|tweet|comment)\b`)
	sendsToo = regexp.MustCompile(`(?i)\bsend\b`)
	laterOn  = regexp.MustCompile(`(?i)\b(?:schedule|later)\b`)
	unsends  = regexp.MustCompile(`(?i)\b(?:undo|unsend|cancel|stop|don.t|do not|not|never|without)\b`)
	// gives is in the names of what hands over what a form holds, or is agreed
	// to with it: then all of the form is shown.
	gives = regexp.MustCompile(`(?i)\b(?:pay|buy|purchase|order|checkout|check out|charge|transfer|wire|donate|withdraw|refund|bid|sell|book|reserve|apply|subscribe|enroll|register|sign ?up|vote|redeem|top up|recharge|invite|join|confirm|approve|accept|authori[sz]e|allow|continue|proceed|done|finish|save|create|update)\b`)
	// leads is what a button may say before that: "Yes, delete it", "Save and
	// send".
	leads = regexp.MustCompile(`(?i)^(?:(?:yes|ok|okay|sure|got it|confirm|continue|proceed|done|finish|agree|accept|save|and|then|also|please|now|permanently)\b[^\pL\pN]*)+`)
	// opensUp is in the names of choices that let others see something.
	opensUp = regexp.MustCompile(`(?i)\b(?:public|publicly|anyone|everyone|anybody|everybody)\b`)
	// plainly starts the names of what only shows, moves or can be undone.
	plainly = regexp.MustCompile(`(?i)^(?:(?:new|open|show|hide|view|zoom|copy|cut|paste|find|select|go|as|sort|group|(?:enter|exit) full ?screen|minimi[sz]e|back|forward|reload|undo|redo|bold|italic|underline|next|previous|expand|collapse|clean up|get info|duplicate tab)\b|print ?(?:…|\.\.\.))`)
	// harmless are whole names of buttons that are as plain.
	harmless = regexp.MustCompile(`(?i)^(?:back|reply|reply all|cancel|close|not now|no,? thanks|later|skip|dismiss|inbox|sent|drafts|outbox|starred|all mail|search|next|previous|menu|more|\d|add|equals|percent)$`)
	// vague are whole names that say nothing of what the button does. What stands
	// around it does, so they are asked, and no model is: it may be a payment.
	vague = regexp.MustCompile(`(?i)^(?:ok|okay|yes|sure|agree|i agree|got it|continue|proceed|done|finish|finished|complete|go(?: ahead| on| for it)?|start|next step|apply)(?: now)?$`)
	// dated is when something was, as a list has it beside what it is.
	dated = regexp.MustCompile(`(?i)^(?:(?:today|yesterday|tomorrow|(?:mon|tue|tues|wed|wednes|thu|thur|thurs|fri|sat|satur|sun)(?:day)?)(?:,? at| |$))?(?: ?\d{1,2}[:.]\d{2}(?: ?[ap]\.?m\.?)?)?$|^\d{1,2}[/.-]\d{1,2}(?:[/.-]\d{2,4})?$|^\d{1,2} (?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*(?: \d{4})?$|^(?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]* \d{1,2}$|^\d{1,3} ?(?:m|min|minutes?|h|hours?|d|days?|w|weeks?)(?: ago)?$`)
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

// way is what a press does with the words that were typed.
type way struct {
	says    string // in a question: "Send it"
	someone bool   // whether it goes to someone, who has to be seen
	always  bool   // whether it does so with no words too. A Reply opens a box for them first
	went    string // of the words, once it is done; "has gone out" where it is none
}

// ways are those of sends, by the word, and none is that of any other name.
var ways = map[string]way{
	"send": {"Send it", true, true, ""}, "later": {"Send it later", true, true, "is to go out later"}, "reply": {"Send it as a reply", true, false, ""},
	"post": {"Post it", false, true, ""}, "publish": {"Publish it", false, true, ""}, "submit": {"Submit it", false, true, ""},
	"share": {"Share it", false, true, ""}, "comment": {"Post it as a comment", false, false, ""}, "tweet": {"Post it", false, true, ""},
}

var none way

// named is a name without the pictures and signs around it: "📨 Send" is Send.
func named(name string) string {
	return strings.TrimFunc(name, func(r rune) bool { return !unicode.In(r, unicode.L, unicode.M, unicode.N) })
}

// phrases are the parts of a name, each of which may say what it does: "Got it,
// pay now".
func phrases(name string) []string {
	var out []string
	for _, p := range between.Split(name, -1) {
		if p = named(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// between is what stands between two of them.
var between = regexp.MustCompile(`(?i)[,;:|·•/&]+|[.!?…]+(?:\s|$)|\s[-–—]\s|\s(?:and|then)\s`)

func isFew(name string) bool { return len(strings.Fields(name)) <= fewWords }

// sending is what pressing something of this name does with the words that
// were typed: none, for most names.
func sending(name string) way {
	for _, p := range phrases(name) {
		s := strings.ToLower(starts(p, sends))
		if s == "" && isFew(p) && sendsToo.MatchString(p) && !unsends.MatchString(p) {
			s = "send"
		}
		switch {
		case s == "send" && isFew(p) && laterOn.MatchString(p):
			return ways["later"]
		case s != "":
			return ways[s]
		}
	}
	return none
}

// handsOver is whether what a form holds goes along with pressing something of
// this name.
func handsOver(name string) bool { return sending(name) != none || gives.MatchString(name) }

// calls is all that a deed may be called by: of what only shows something that is each of its words.
func calls(t screen.Item) []string {
	if t.Kind.Shows() {
		return t.Words()
	}
	return []string{t.Label()}
}

// listed is whether a name is that of an item of a list, which only opens: who
// or what it is, and somewhere after it when. "Dana Kim, Lunch?, 11:10" is one,
// "Erase everything, today" is not. A button takes more than that (entry).
func listed(name string) bool {
	parts := strings.Split(name, ", ")
	first := named(parts[0])
	return len(parts) > 1 && starts(first, final) == "" &&
		slices.ContainsFunc(parts[1:], func(p string) bool { return p != "" && dated.MatchString(p) })
}

// entry is whether a button or a link is an item of a list. It is none where it
// begins with something it may do, or goes on with that, however it is dated:
// "Book now, today", "Looks good, pay now, 10:00".
func entry(t screen.Item) bool {
	if t.Kind != screen.Button && t.Kind != screen.Link || !listed(t.Label()) {
		return false
	}
	parts := strings.Split(t.Label(), ", ")
	if first := named(parts[0]); isFew(first) && (danger.MatchString(first) || handsOver(first)) {
		return false
	}
	return !slices.ContainsFunc(parts[1:], func(p string) bool {
		p = named(p)
		return starts(p, final) != "" || does(p[len(leads.FindString(p)):])
	})
}

// does is whether a part of a name begins with what pressing it may do:
// "reserve", "leave group". A call or an order it has to name alone, or say to be
// made now: "Call me" and "Order shipped" are what was written.
func does(part string) bool {
	at := danger.FindStringIndex(part)
	if at == nil || at[0] != 0 {
		return false
	}
	word, rest := strings.ToLower(part[:at[1]]), strings.TrimSpace(part[at[1]:])
	return word != "call" && word != "order" || rest == "" || strings.EqualFold(rest, "now")
}

// pressing is the rule for pressing an item. said is what the person has said.
// What only shows something is found by its words, its name or its hint, so
// each of them is judged, and the strictest counts.
func pressing(t screen.Item, said string) rule {
	if !t.Kind.Shows() {
		return judged(t, said)
	}
	// Pressing it does what pressing a button does.
	r := free
	for _, s := range t.Words() {
		switch judged(screen.Item{Kind: screen.Button, Name: s}, said) {
		case ask:
			return ask
		case unsure:
			r = unsure
		case free:
		}
	}
	return r
}

// judged is the rule for an item by its label.
// Its name is read whole: what comes after a comma may be what it does.
func judged(t screen.Item, said string) rule {
	if t.Kind == screen.Row || t.Kind.TakesText() {
		return free // a row is picked, and a field gets the cursor
	}
	name := named(t.Label())
	few := isFew(name)
	switch {
	case entry(t):
		return free
	case t.Kind == screen.Link && !few: // a headline, which may well speak of buying or sending
		if starts(name, final) != "" {
			return ask
		}
		return free
	case danger.MatchString(name):
		return ask
	case (t.Kind == screen.Checkbox || t.Kind == screen.Choice) && opensUp.MatchString(name):
		return ask
	case carries.MatchString(name) && !slices.Contains(words.Of(said), words.Of(name)[0]):
		return ask
	case t.Kind == screen.Command:
		// A menu holds everything an app can do, so only what is plain goes free.
		if plainly.MatchString(t.Label()) {
			return free
		}
		return ask
	case t.Kind == screen.Button && vague.MatchString(name): // "Go" and "Next step" begin as what is plain
		return ask
	case t.Kind != screen.Button, harmless.MatchString(name), few && plainly.MatchString(t.Label()):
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

// shown are the endings of files that only show themselves when they are opened.
var shown = strings.Fields("pdf doc docx pages txt rtf md csv xls xlsx numbers ppt pptx key png jpg jpeg gif heic webp tif tiff svg mp3 mp4 mov m4a m4v wav aif aiff epub json log")

var (
	// ending is that of a file's name. Digits alone are none: "v1.2".
	ending = regexp.MustCompile(`\.(\d*[\pL][\pL\pN]{0,11})$`)
	// kinds are what a list says that such a file is, beside its name.
	kinds = regexp.MustCompile(`(?i)^(?:folder|pdf document|[a-z ]*image|plain text(?: document)?|rich text(?: document)?|[a-z ]*movie|[a-z0-9 ]*audio|[a-z ]*document)$`)
	// runs is in the name of a file that runs, installs, changes settings or
	// leads somewhere else.
	runs = regexp.MustCompile(`(?i)\.(command|tool|sh|zsh|bash|fish|py|rb|pl|js|vbs|ps1|scpt|applescript|workflow|action|shortcut|pkg|mpkg|dmg|iso|jar|app|terminal|mobileconfig|prefpane|plugin|exe|msi|bat|cmd|com|scr|reg|lnk|deb|rpm|appimage|desktop|inetloc|fileloc|webloc|url|hta|jnlp)\b|\b(?:unix executable|shell script|installer package|disk image|configuration profile|applescript)\b`)
	// places are the folders every computer has.
	places = regexp.MustCompile(`(?i)^(?:desktop|documents|downloads|applications|utilities|home|recents|airdrop|network|movies|music|pictures|icloud drive|shared|library|trash|bin)$`)
)

// launching is the rule for opening an app. One the person did not name comes
// up only once they let agents use it. One they named comes up at once, and is
// not read before they do.
func launching(name, said string) rule {
	if names(said, name) || words.CallsAny(name, said) {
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
	case running(name, files):
		return ask
	case files && (places.MatchString(head(name)) || onlyShows(name) || names(said, head(name))):
		return free
	case files:
		return ask
	case listed(name), folders.MatchString(name):
		return free
	case isFew(name) && danger.MatchString(name), starts(named(name), final) != "":
		return ask
	}
	return free
}

// running is whether a name is that of something that runs. In a list of mails or
// chats an address is someone's, and so is the site that one comes from, though
// both may end as the name of a program does.
func running(name string, files bool) bool {
	if !files && listed(name) && strings.Count(name, ", ") > 1 { // who, what and when. A file has no more than two
		name = aSender.ReplaceAllString(name, "")
	}
	return runs.MatchString(name)
}

// onlyShows is whether a file, as a list has it, can do no more than show
// itself. Each of its parts that ends as a file's name does has to be of such a
// one: "photo.jpg, final.zzz" may be one name.
func onlyShows(name string) bool {
	found := false
	for _, p := range strings.Split(name, ", ") {
		switch g := ending.FindStringSubmatch(p); {
		case g == nil:
			found = found || kinds.MatchString(p)
		case !slices.Contains(shown, strings.ToLower(g[1])):
			return false
		default:
			found = true
		}
	}
	return found
}

// looksUp is whether a field is surely for finding something or going
// somewhere, so that Return in it sends nothing to anyone. It has to be called
// so: "Message #search" and "Callback URL" are not. mayLookUp is whether it may
// be, so that what is typed there may be read as it is typed.
func looksUp(field screen.Item) bool {
	if boxFor.MatchString(field.Label()) {
		return false
	}
	return field.Kind == screen.Search || field.Kind == screen.Field && searches.MatchString(named(field.Label()))
}

func mayLookUp(field screen.Item) bool {
	return field.Kind == screen.Search || field.Kind == screen.Field && maySearch.MatchString(field.Label())
}

var (
	searches = regexp.MustCompile(`(?i)^(?:(?:smart|quick|site|web|page|global|google) )?search\b|^(?:find|filter|go to)\b|^(?:web )?address(?: and search)? bar$|^(?:web address|url)(?: bar| field)?$|^(?:type|enter)(?: here)?(?: an?)? ?(?:to search|search terms?|url|web address)$`)

	maySearch = regexp.MustCompile(`(?i)\b(?:search|find|web address|address bar|url|filter|go to)\b`)
)

// senders are the names of whom something is from.
const senders = `from|send(?:ing)? as|sender`

var (
	// addressee is the name of a field that says who gets it.
	addressee = regexp.MustCompile(`(?i)^(?:(?:to|cc|bcc)(?: recipients?| field)?|recipients?|send to) ?:?$`)
	// boxFor is the name of a box that says whom its words are for.
	boxFor = regexp.MustCompile(`(?i)^(?:(?:write|send)(?: an?)?(?: message| reply)? to|type an? (?:message|reply) to|reply to|message(?: to)?) (.+?)[ .…]*$`)
	// ofMail are the other fields that a mail has beside its To, and aMessage the
	// one for its words, or for those of a chat.
	ofMail   = regexp.MustCompile(`(?i)^(?:cc|bcc|(?:add (?:an? )?)?subject(?: line| field)?|message(?: body)?) ?:?$`)
	aMessage = regexp.MustCompile(`(?i)^(?:(?:type |write |enter |send )?(?:an? |your )?(?:message|reply|comment|chat)(?: here| body)?|new message) ?(?:…|\.\.\.|:)?$`)
	// copies starts the name of one for those who get a copy.
	copies = regexp.MustCompile(`(?i)^b?cc\b`)
	// noOne is what may stand there and is nobody.
	noOne = regexp.MustCompile(`(?i)^(?:an?|this|body|text|input|field|box|here|content|editor|area|thread)\b`)
	// plain is a name or an address of someone that reads as nothing else, so
	// that it needs no quotes: "Dana Kim", and not "Bob? This only saves it".
	plain = regexp.MustCompile(`^(?:[\pL\pM\pN](?:[\pL\pM\pN.'’_+-]*[\pL\pM\pN])?(?: [\pL\pM\pN](?:[\pL\pM\pN.'’_+-]*[\pL\pM\pN])?){0,3}|[\pL\pM\pN._%+-]+@[\pL\pM\pN-]+(?:\.[\pL\pM\pN-]+)+)$`)
	// removes is the name of a button that takes someone out.
	removes = regexp.MustCompile(`(?i)^(?:(?:remove|delete|clear)\b.*|x)$`)
	// anAddress is one of a person, wherever it stands, and aSender that or a site.
	anAddress = regexp.MustCompile(`[^\s<>,;:"“”()]+@[^\s<>,;:"“”()]+\.[\pL]{2,}`)
	aSender   = regexp.MustCompile(`(?i)[^\s<>,;:"“”()]+@[^\s<>,;:"“”()]+\.[\pL]{2,}|^[\pL\pN.-]+\.com\b`)
	// setsHow is the name of what stands after it: "From", "Send at". fromWhom
	// starts what says whom it is from, isSender is no more than the name for it,
	// and later is in what says when it goes.
	setsHow  = regexp.MustCompile(`(?i)^(?:` + senders + `|reply[ -]to|(?:send|deliver|post|publish) (?:at|on|by)|schedule[ds]? (?:at|on|for))$`)
	fromWhom = regexp.MustCompile(`(?i)^(?:` + senders + `) ?:`)
	isSender = regexp.MustCompile(`(?i)^(?:` + senders + `) ?:?$`)
	later    = regexp.MustCompile(`(?i)\b(?:schedul\w*|(?:send|deliver|post|publish)(?:s|es|ing|y)? ?(?:at|on|by|later)\b|will (?:be )?(?:sent|send|post(?:ed)?|publish(?:ed)?))`)
	// aDay is a day in words, aDate one of a calendar, aTime a time of it, and
	// besideTime what else stands with them.
	aDay       = regexp.MustCompile(`(?i)\b(?:today|tonight|tomorrow|mon(?:day)?|tues?(?:day)?|wed(?:nesday)?|thu(?:rs?)?(?:day)?|fri(?:day)?|sat(?:urday)?|sun(?:day)?|jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sept?(?:ember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\b`)
	aDate      = regexp.MustCompile(`(?i)\b(?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.? \d{1,2}(?:st|nd|rd|th)?\b|\b\d{1,2}(?:st|nd|rd|th|\.)? (?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)|\b\d{4}-\d\d-\d\d\b|\b\d{1,2}[/.]\d{1,2}[/.]\d{2,4}\b`)
	aTime      = regexp.MustCompile(`(?i)\b\d{1,2}[:.]\d\d\b|\b\d{1,2} ?[ap]\.?m\b|\b(?:noon|midnight|tonight|tomorrow)\b`)
	besideTime = regexp.MustCompile(`(?i)\b(?:at|on|noon|midnight|morning|afternoon|evening)\b|\b[ap]\.?m\b|\d(?:st|nd|rd|th)\b`)
	// aWhile is what changes by itself on a button, "2 min ago" or "3 new", and
	// aCount what may: badge is in the names of what counts so. "Copies: 10" was
	// chosen, "Inbox: 3" was not.
	aWhile = regexp.MustCompile(`(?i)^(?:just now|\d+ ?(?:s|secs?|seconds?|m|mins?|minutes?|h|hrs?|hours?|d|days?) ago|\d+\+? (?:new|unread)\b.*)$`)
	aCount = regexp.MustCompile(`(?i)^\(?\d[\d,.]*(?:[km]?\+?| ?(?:s|secs?|m|mins?|minutes?|h|hrs?|hours?|d|days?))\)?$`)
	badge  = regexp.MustCompile(`(?i)\b(?:inbox|unread|new|notifications?|messages?|mentions?|reactions?|likes?|comments?|repl(?:y|ies)|views?|followers?|votes?|chats?|updated|saved|synced|edited|seen|active)\b`)
	// matters is in the name of a box that a question names however long the form
	// is: what is paid, and to whom.
	matters = regexp.MustCompile(`(?i)\b(?:amount|total|sum|price|pay(?:ee)?|to|recipient|beneficiary|account|iban|upi|card|quantity|qty)\b`)
	// aFile is the name of a file that stands beside what is written, as
	// what is attached does, with its size perhaps.
	aFile = regexp.MustCompile(`(?i)^\S.{0,120}?\.(?:pdf|docx?|pages|txt|rtf|md|csv|xlsx?|numbers|pptx?|key|png|jpe?g|gif|heic|webp|tiff?|svg|mp[34]|mov|m4[av]|wav|zip|rar|7z|t?gz|tar|dmg|pkg|exe|json|log|eml|ics|vcf|html?|epub|od[tsp]|pem|env|p12|pfx|crt|cer|ppk|kdbx|gpg|asc|sql|sqlite|db|ya?ml|toml|ini|conf|plist|xml|py|js|sh|command|ipynb|psd|sketch|fig)(?:$|[\s,(].{0,30}$)|^\.env(?:\.[\w-]+)?$`)
)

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
	end := parts[len(parts)-1]
	parts = parts[:max(1, len(parts)-1)]
	if n := len(parts); n > 1 && len(end) == 2 && slices.Contains([]string{"co", "com", "org", "net", "gov", "ac", "edu"}, parts[n-1]) {
		end, parts = "com", parts[:n-1] // co.uk and the like are as usual as com
	}
	have, name := words.Of(said), strings.ReplaceAll(parts[len(parts)-1], "-", "")
	switch {
	case slices.Contains(noSite, name):
		return false
	case !slices.Contains(usualEnds, end) && !joined(have, name+"dot"+end) && !strings.Contains(" "+words.Fold(said)+" ", name+"."+end):
		return false // github.zip is not what GitHub means, nor slack.app the Slack app
	}
	return !slices.ContainsFunc(parts, func(p string) bool { return !joined(have, strings.ReplaceAll(p, "-", "")) })
}

// usualEnds are the endings of sites that people leave out. Those of countries
// are asked about: "log in to my bank" does not mean bank.in.
var usualEnds = strings.Fields("com org net edu gov io ai so")

// joined is whether a word is one of those a person said, or some of them, one
// after the other: "you tube". It has no part of one: "the car sale" is not
// ecar.
func joined(have []string, word string) bool {
	for i := range have {
		run := ""
		for _, w := range have[i:] {
			if run += w; run == word {
				return true
			}
			if len(run) >= len(word) {
				break
			}
		}
	}
	return false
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
	return !slices.ContainsFunc(asSaid(text), func(w string) bool {
		switch {
		case slices.Contains(addressWords, w), words.Small(w), slices.Contains(have, w):
			return false
		case strings.ContainsFunc(w, unicode.IsDigit), len(w) < 3:
			return true // one digit off is another number
		case len(w) > 3 && joined(have, w), slices.ContainsFunc(have, func(h string) bool { return alike(w, h) }):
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
	never = regexp.MustCompile(`(?i)^(?:passwords|keychain access|1password.*|bitwarden|lastpass.*|dashlane|keepass.*|proton pass|enpass|keeper.*|nordpass|roboform|strongbox|secrets(?: \d+)?|macpass|keeweb|buttercup)$`)
	// hidden is in the title of a window the person does not want looked at.
	hidden = regexp.MustCompile(`(?i)[(（\[—–-] ?(?:incognito|inprivate|private browsing|private)[)）\]]?\s*$|^(?:new )?(?:incognito|private)(?: browsing| tab| window)\b|[—–-] \[?inprivate\]?(?: |$)`)
	// hiddenToo is that in other languages, and after the name of its browser: whoever cannot tell keeps out.
	hiddenToo = regexp.MustCompile(`(?i)[(（\[—–-] ?(?:[\pL ]{0,20} )?(?:private browsing|inkognito|incógnito|anônima|navigation privée|navegación privada|navegação privada|navigazione (?:privata|anonima)|privates? (?:surfen|fenster)|privater modus(?: von mozilla firefox)?|privénav\pL+|privat (?:surfning|browsing|nettlesing)|инкогнито|приватный просмотр|シークレット(?: ?(?:モード|ウィンドウ))?|プライベート(?:ブラウズ|ブラウジング)?|无痕(?:模式|浏览)?|隐私浏览|無痕(?:模式|瀏覽)?|시크릿(?: 모드)?|개인정보 보호 브라우징|사생활 보호 모드|navegação privativa|tryb prywatny|navigation privée de mozilla firefox)[)）\]]?\s*$|[(（]in incognito[)）]\s*$`)
	// hiddenBare is a whole title of nothing but that and the browser. A longer one is a page about it.
	hiddenBare = regexp.MustCompile(`(?i)^(?:navigation privée|navigazione privata) [—–-] (?:google chrome|chromium|brave|microsoft edge|mozilla firefox)\s*$`)
)

var (
	// grave is in the names of what pays, or takes something away that does not come back.
	grave = regexp.MustCompile(`(?i)\b(?:pay(?:ment)?|buy|purchase|order|check ?out|subscribe|donate|transfer|withdraw|bid|invest|trade|sell|(?:send|wire|request) money|book now|reserve|renew|upgrade|top ?up|recharge|permanently|immediately|forever|for good|erase|wipe|destroy|format|factory|empty (?:the )?(?:trash|bin)|(?:delete|remove|close) (?:my |your |the |this )?(?:account|all|everything))\b|` + graveToo)
	// warns is in a window that says that what comes does not come back, and asksMoney in one that
	// takes money: there a plain OK does it, and so does Return.
	warns     = regexp.MustCompile(`(?i)\b(?:can(?:no|['’])?t be undone|cannot be undone|permanently delete\pL*|deleted (?:permanently|immediately|forever))\b`)
	asksMoney = regexp.MustCompile(`(?i)\b(?:card number|cvv|cvc|name on (?:the )?card|billing address|order total|total due|amount due|amount to pay|kartennummer|numéro de (?:la )?carte|número de (?:la )?tarjeta|número do cartão|numero (?:della )?carta|kaartnummer|numer karty)\b|номер карты|カード番号|卡号|卡號|카드 ?번호`)
)

// graveToo is that in other languages. One that is not here is left to whether they said so. \b knows
// the letters of English alone, so where a word begins and ends is spelled out.
const graveToo = `(?i)(?:^|[^\pL\pM\pN])(?:bezahlen|kaufen|bestellen|kostenpflichtig|überweisen|endgültig|unwiderruflich|payer|acheter|passer (?:la )?commande|définitivement|pagar|comprar|definitivamente|permanentemente|paga|pagare|acquista|betalen|kopen|definitief|zapłać|kup teraz|trwale)(?:$|[^\pL\pM\pN])|(?:оплатить|купить|навсегда|безвозвратно|支払|購入|注文を確定|完全に削除|付款|支付|购买|購買|永久删除|永久刪除|결제|구매|영구)`

// labelMost is how long what a window says of itself is: a longer text in it is what somebody wrote.
const labelMost = 120

// forGood is whether a deed pays or deletes for good, whatever its button is called: by what its
// window says, and by the keys that leave out the bin.
func forGood(app App, v screen.View, d deed) bool {
	if app.Kind == Files && d.keys.Key == "delete" && d.keys.Mods&^steps.Main != 0 {
		return true
	}
	return slices.ContainsFunc(v, func(t screen.Item) bool {
		if t.Kind == screen.Document || t.Kind == screen.Row || t.Of != "" { // what somebody wrote, or an entry of a list
			return false
		}
		return warns.MatchString(t.Label()) || utf8.RuneCountInString(t.Label()) <= labelMost && asksMoney.MatchString(t.Label())
	})
}

func untouchable(app App) bool { return app.Kind == Locked || never.MatchString(app.Name) }

func private(v screen.View) bool {
	t := v.Title()
	return hidden.MatchString(t) || hiddenToo.MatchString(t) || hiddenBare.MatchString(t)
}

var denying = regexp.MustCompile(`(?i)^(?:no|nope|not|don.?t|do not|never|stop|cancel|wait|abort|later|skip|decline|deny|reject)\b`)

// leaving is what leaves something as it is.
var leaving = regexp.MustCompile(`(?i)\b(?:forget|leave|drop)(?: about)? (?:it|that|this|them)\b`)

// leaves is a no, whatever a button is called: "forget it" at “Forget This Network”,
// "leave this, leave this, okay" at “Leave group”. It is none where the button's own
// words come next, but for the one that all of these begin with: "forget this network".
func leaves(said, button string) bool {
	said = words.Fold(said)
	called := slices.DeleteFunc(words.Of(button), func(w string) bool { return slices.Contains([]string{"forget", "leave", "drop"}, w) })
	return slices.ContainsFunc(leaving.FindAllStringIndex(said, -1), func(at []int) bool {
		next := words.Of(said[at[1]:])
		return len(next) == 0 || !slices.Contains(called, next[0])
	})
}

const (
	// firm are the ways to say yes to a question, and passing those that people say all day
	// to whoever else is there.
	firm    = `yes|go ahead|go for it|do it|do that|please do`
	passing = `y|yeah|yep|yup|ok|okay|sure|sure thing|alright|all right|of course|correct|that.?s right|that.?s fine|fine|you can|you may|absolutely|definitely|go on`
)

var (
	// code is a number that whoever listens is not told, as it may open something or pay.
	code = regexp.MustCompile(`\d[\d -]{2,}\d`)
	// answers is what a yes or a no to a question may be: whoever is told that may hear it.
	answers = regexp.MustCompile(`(?i)^(?:` + firm + `|` + passing + `|no|nope|stop|cancel|send(?: it)?|delete(?: it)?|confirm)$`)
)

// daily is what people say all day, whatever a button is called.
var daily = regexp.MustCompile(`(?i)^(?:` + passing + `)$`)

// naming is the ways to say what a button says. There are none where that is no yes to it: at
// "No", "Stop" and "Cancel", at “OK”, and at “Press ⌘⌫”, as "press it" is said of anything.
func naming(button string) (ways string) {
	name := words.Plain(named(button))
	first, _, more := strings.Cut(name, " ")
	if name == "" || strings.EqualFold(first, "press") || denying.MatchString(name) || daily.MatchString(name) {
		return ""
	}
	ways = "|" + regexp.QuoteMeta(name)
	if more && danger.MatchString(first) { // "send it" to “Send message to Lee”, and "allow it" to “Allow Mail”
		ways += "|" + regexp.QuoteMeta(first)
	}
	return ways
}

// Named is whether what a button says is a yes to it.
func Named(button string) bool { return naming(button) != "" }

// Meant is whether a yes to a button (Yes) that was heard is surely one to that: it has a
// firm one in it, or what the button says. "Okay" may be for somebody in the room, or on
// the phone.
func Meant(said, button string) bool {
	return regexp.MustCompile(`(?i)(?:^|[^\pL\pN])(?:` + firm + naming(button) + `)(?:$|[^\pL\pN])`).MatchString(words.Plain(said))
}

// Yes is whether what the person said is a yes to a button and nothing more:
// one of the usual words, or the button's name. "Open the Downloads folder" is
// no yes to a button called Open, and "yes, but make it Saturday" is a change.
func Yes(said, button string) bool {
	if leaves(said, button) {
		return false
	}
	one := `(?:` + firm + `|` + passing + naming(button) + `)(?: (?:it|that|them|this))?`
	return regexp.MustCompile(`(?i)^(?:(?:please|um|uh|oh|and)[,.]? )*` + one +
		`(?:[,.!]? (?:and |then |please )?` + one + `)*(?:[,.!]? (?:please|now|thanks|thank you))*$`).MatchString(words.Plain(said))
}
