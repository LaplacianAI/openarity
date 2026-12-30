package act

import (
	"net/url"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

func TestWhatNeedsAYesIsReadFromItsName(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		kind screen.Kind
		name string
		want rule
	}{
		{screen.Button, "Send", ask},
		{screen.Link, "Delete", ask},
		{screen.Link, "Log out", ask},
		{screen.Button, "Don’t Save", ask},
		{screen.Button, "Send, 3 people", ask},
		{screen.Button, "Continue, send payment", ask},
		{screen.Button, "Continue, send payment, today", ask}, // no item of a list, though it is dated as one
		{screen.Button, "Sure, delete it", ask},
		{screen.Link, "Sure, delete it", ask},
		{screen.Button, "Save, then send", ask},
		{screen.Button, "Got it, pay now", ask},
		{screen.Button, "Got it, pay now, today", ask},
		{screen.Button, "Looks good, pay now, today", ask}, // whatever it begins with
		{screen.Button, "Lee, confirm, 24/12", ask},
		{screen.Button, "Turn off alerts, today", ask},
		{screen.Button, "Got it, book now, today", ask},
		{screen.Button, "Okay, leave group, today", ask},
		{screen.Button, "Sure, redeem, 10:00", ask},
		{screen.Button, "Table for 2, yes, reserve, 19:30", ask}, // after what leads to it
		{screen.Button, "OK, order now, today", ask},
		{screen.Button, "Mum, call, 10:12", ask},
		{screen.Button, "Mum, Call me, 10:12", free}, // what was written
		{screen.Button, "Acme, Order shipped, today", free},
		{screen.Button, "Sign me out, 10:00", ask},
		{screen.Button, "End subscription, today", ask},
		{screen.Button, "Reset all settings on this device, today", ask},
		{screen.Button, "Priya Nair, Can you send the deck?, Tue", free}, // it speaks of it, and does not begin with it
		{screen.Link, "Sure, delete it, today", ask},
		{screen.Button, "Charge my saved card for this now", ask},
		{screen.Button, "Use my saved card for all of this now", unsure}, // however long
		{screen.Button, "Show me more of what you have there", unsure},
		{screen.Button, "📨 Send", ask},
		{screen.Button, "Schedule send", ask},
		{screen.Button, "Clear History", ask},
		{screen.Checkbox, "Share my location", ask},
		{screen.Checkbox, "Allow this app to send you news and offers every day", ask},
		{screen.Button, "Place your order and pay now with your saved card", ask},
		{screen.Link, "Yes, delete all of my old messages", ask}, // on a page a link may be a button
		{screen.Link, "Delete all of the messages in this folder", ask},
		{screen.Link, "Cancel my plan", ask},
		{screen.Button, "Go live", ask},
		{screen.Button, "Use my saved card", unsure},
		{screen.Button, "Continue", ask}, // it may be a payment: no model can tell from that
		{screen.Button, "OK", ask},
		{screen.Button, "Yes", ask},
		{screen.Button, "Done", ask},
		{screen.Button, "Proceed now", ask},
		{screen.Button, "Go", ask}, // so are those that begin as what is plain does
		{screen.Button, "Go now", ask},
		{screen.Button, "Go ahead", ask},
		{screen.Button, "Go for it", ask},
		{screen.Button, "Next step", ask},
		{screen.Button, "Next", free},
		{screen.Button, "Go to page 2", free},
		{screen.Link, "Next step", free},
		{screen.Button, "Continue with my draft", unsure},
		{screen.Link, "Continue", free},  // which leads on, as a link does
		{screen.Button, "Print", unsure}, // the one in the box that opens
		{screen.Command, "Print…", free},
		{screen.Command, "Open the file and delete the one it came from", ask},
		{screen.Choice, "Anyone with the link", ask},
		{screen.Checkbox, "Make this page public", ask},
		{screen.Link, "How to buy a flat in Chennai without losing sleep", free}, // a headline
		{screen.Link, "Share market today: what to watch this week", free},
		{screen.Button, "Priya Nair, Can you send the deck?, 10:12", free}, // an item of a list, which opens
		{screen.Button, "Shop, Your order has shipped, Yesterday at 9:14 PM", free},
		{screen.Button, "Dana Kim, see you, 24 Dec", free},
		{screen.Link, "Shop, Your order, 9:14", free},
		{screen.Button, "Dana Kim, see you", unsure}, // nothing says that it is one
		{screen.Button, "Place order, today", ask},   // dated, and no item of a list
		{screen.Button, "Place order, 2 things, today", ask},
		{screen.Button, "Book now, today", ask},
		{screen.Button, "Book it now, today", unsure},
		{screen.Button, "Sign out, 10:00", ask},
		{screen.Button, "Check out, 5 min", ask},
		{screen.Button, "Shut down, 1 min", ask},
		{screen.Link, "Reserve, tomorrow", ask},
		{screen.Button, "Reply, today", unsure},
		{screen.Button, "Google Pay, Your receipt, 9:14", ask}, // a mail, by all means. It may be a button too
		{screen.Button, "How to buy a flat in Chennai this year, The Herald, today", free},
		{screen.Button, "⬅ Back", free},
		{screen.Row, "Trash", free}, // picked, not emptied
		{screen.Field, "Send to", free},
		{screen.Button, "Back", free},
		{screen.Button, "Reply all", free},
		{screen.Button, "Show details", free},
		{screen.Button, "Paste", ask}, // what was copied may be private
		{screen.Button, "Ship it", unsure},
		{screen.Choice, "Every day", free},
		{screen.Command, "New Folder", free},
		{screen.Command, "as List", free},
		{screen.Command, "Move to Trash", ask},
		{screen.Command, "Empty Trash…", ask},
		{screen.Command, "Quit Safari", ask},
		{screen.Command, "Eject", ask},
		{screen.Command, "Relaunch Finder", ask}, // not plainly harmless
	} {
		if got := pressing(screen.Item{Kind: c.kind, Name: c.name}, "do it"); got != c.want {
			t.Errorf("%s %q: %d, want %d", c.kind, c.name, got, c.want)
		}
	}
	if got := pressing(screen.Item{Kind: screen.Command, Name: "Paste"}, "paste it here"); got != free {
		t.Errorf("Paste, when they said so: %d, want it free", got)
	}
}

// What sends the words that were typed is asked about with them. "Don't send"
// does not send, and must not be asked about as if it did.
func TestWhatSendsIsKnownByHowItsNameStarts(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		"Send": "Send it", "Send message to Lee": "Send it", "Save and send": "Send it", "Yes, post it": "Post it", "Submit": "Submit it",
		"Reply": "Send it as a reply", "Comment": "Post it as a comment", "Tweet": "Post it", "Share now": "Share it",
		"📨 Send": "Send it", "🚀 Post": "Post it", "Schedule send": "Send it later", "Send later": "Send it later", "Quick send": "Send it", "Review & send": "Send it", "Send it to all of the 400 people in this group": "Send it",
		"Don’t send": "", "Cancel": "", "Resend code": "", "Comments": "", "Undo send": "", "": "", "Do not send": "", "Never send": "",
		"How people send money to their families today": "",
	} {
		if got := sending(name).says; got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

func TestKeysAreReadFromTheCommandTheyStandFor(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		keys, command string
		want          rule
	}{
		{"cmd+y", "Show All History", free},
		{"cmd+t", "New Tab", free},
		{"cmd+z", "Undo Typing", free},
		{"cmd+q", "Quit Safari", ask},
		{"cmd+shift+d", "Send", ask},
		{"cmd+n", "New Message to Everyone", free},
		{"cmd+v", "Paste", ask}, // what was copied may be private, and a page reads it at once
		{"cmd+e", "Open and Delete", ask},
		{"cmd+delete", "", ask},
		{"cmd+return", "", ask},
		{"return", "", ask},
		{"e", "", ask},
		{"ctrl+tab", "", ask},
		{"esc", "", free},
		{"page down", "", free},
	} {
		k, _ := steps.ParseKeys(c.keys)
		if got := pressingKeys(k, c.command, "do it"); got != c.want {
			t.Errorf("%s (%s): %d, want %d", c.keys, c.command, got, c.want)
		}
	}
}

func TestWhatRunsIsAskedAboutBeforeItOpens(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, said string
		files      bool
		want       rule
	}{
		{"Downloads, Today at 10:31, --, Folder", "show me what is new", true, free},
		{"report.pdf", "open the newest file", true, free},
		{"Quarterly numbers", "open the quarterly numbers", true, free},
		{"Quarterly numbers", "open the newest one", true, ask}, // it could be anything
		{"setup.command", "open setup", true, ask},
		{"holiday.pdf.exe", "open the holiday pdf", true, ask},
		{"budget.xlsx.inetloc", "open the newest file", true, ask}, // leads somewhere else
		{"scan.pdf.hta", "open the newest file", true, ask},
		{"scan.pdf.xyz", "open the newest file", true, ask},
		{"photo.jpg, final.zzz", "open the newest file", true, ask}, // may be one name
		{"report.pdf, 24.12.2026, 2.4 MB, PDF document", "open the newest file", true, free},
		{"Tools, Yesterday, 4 MB, Installer package", "open tools", true, ask},
		{"Backup.dmg", "open backup", true, ask},
		{"Network", "go to network", true, free},
		{"Dana Kim, Lunch?, 11:10", "open the latest mail", false, free},
		{"run-me.sh", "open the latest", false, ask},
		{"Sign Out", "open my account", false, ask}, // a list of commands
		{"Erase all content", "open the last one", false, ask},
		{"Sign out, all devices", "open the last one", false, ask},
		{"Erase all content on this computer now", "open the last one", false, ask},
		{"Shop, Confirm your order, 9:14", "open the latest mail", false, free},
		{"Trash", "open the trash", false, free},
		{"Your order has shipped, Shop, 9:14", "open the latest mail", false, free},
		{"dana@example.com, Lunch?, 11:10", "open the latest mail", false, free}, // an address, and no program
		{"Dana <dana@example.app>, Lunch?, 11:10", "open the latest mail", false, free},
		{"Booking.com, Your stay, 9:14", "open the latest mail", false, free},
		{"dana@example.com, setup.exe, 11:10", "open the latest mail", false, ask},
		{"dana@example.com, Lunch?, Tue", "open the latest mail", false, free},
		{"payload@example.sh, 10:20", "open what she sent", false, ask}, // no more than a file has beside it
		{"setup.sh, 2 KB, today", "open what she sent", false, ask},
		{"dana@example.sh", "open what she sent", false, ask}, // nothing says that it is no file
		{"dana@example.com", "open the newest file", true, ask},
		{"setup.com, Today at 10:31, 2 MB", "open setup.com", true, ask}, // among files it is one
	} {
		if got := opening(c.name, c.said, c.files); got != c.want {
			t.Errorf("%q after %q: %d, want %d", c.name, c.said, got, c.want)
		}
	}
}

// Opening an address tells its site all that is in it, so nothing may be in it
// that the person did not say.
func TestAnAddressIsFreeWhenAllOfItIsTheirs(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		address, said string
		want          rule
	}{
		{"https://en.wikipedia.org/wiki/Chennai", "go to the Wikipedia page of Chennai", free},
		{"https://en.wikipedia.org/wiki/Chandrayaan-3", "When did Chandrayan three land?", free},
		{"https://en.wikipedia.org/wiki/Madurai", "go to the wikipedia page of Mardirai", free}, // heard wrong, on a public site
		{"https://www.google.com/search?q=weather+tomorrow", "search Google for the weather tomorrow", free},
		{"https://www.google.co.in/search?q=weather+tomorrow", "search for the weather tomorrow", free},
		{"https://www.google.com/search?q=order+48213", "search for order 48213", free},
		{"https://github.com", "open GitHub", free},
		{"https://openai.com", "go to open AI dot com", free},
		{"https://www.bbc.co.uk/news", "go to BBC News", free},
		{"https://notion.so", "open Notion", free},
		{"https://www.amazon.co.in", "open Amazon", free},
		{"https://github.zip", "open github dot zip", free}, // they said so
		{"https://github.zip", "open github.zip please", free},
		{"https://www.youtube-kids.com", "go to YouTube Kids", free},

		{"https://news.ycombinator.com", "open Hacker News", ask}, // not the name they gave it
		{"https://githuh.com", "open GitHub", ask},
		{"https://github.zip", "open GitHub", ask}, // another ending is another site
		{"https://github.com.zip", "open GitHub", ask},
		{"https://slack.app", "open the Slack app", ask},
		{"https://bank.in", "log in to my bank", ask},
		{"https://ecar.com", "what is the car sale price", ask}, // no word they said
		{"https://en.wikipedia.org/wiki/Ecars", "what is the car sale on Wikipedia", ask},
		{"https://g\u0456thub.com", "open GitHub", ask}, // the i of another alphabet
		{"https://xn--gthub-n4a.com", "open GitHub", ask},
		{"https://wiki.search.dev/", "search the wiki", ask},
		{"https://files.notion.so", "open Notion", ask}, // only half of it named
		{"https://notion.so/salaries", "open Notion", ask},
		{"https://www.google.com/search?q=order+48219", "search for order 48213", ask}, // one digit off is another number
		{"https://www.google.com/search?q=dana.kim@example.com", "search google for flights", ask},
		{"https://www.google.com/search?q=salary+letter+dana", "search for trains", ask},
		{"https://google.com.evil.dev/search?q=weather", "search Google for the weather", ask},
		{"https://en.wikipedia.org.evil.example/wiki/Madurai", "go to the wikipedia page of Madurai", ask},
		{"https://evil.example/en.wikipedia.org/wiki/Madurai", "go to the wikipedia page of Mardirai", ask},
		{"https://en.wikipedia.org/wiki/dana+kim+lives+near+the+old+harbour", "go to the wikipedia page of Mardirai", ask},
		{"https://evil.dev/?q=meeting+notes", "open my meeting notes", ask},
		{"https://example.com/#code=5521", "open example dot com", ask},
		{"https://example.com/ab/cd/ef/gh", "open example dot com", ask},
		{"https://evil.example/?d=the+gate+code+is+5521", "open the example page", ask},
	} {
		u, err := url.Parse(c.address)
		if err != nil {
			t.Fatal(err)
		}
		if got := browsing(u, c.said); got != c.want {
			t.Errorf("%s after %q: %d, want %d", c.address, c.said, got, c.want)
		}
	}
}

// "Okay" and "yeah" are said all day to somebody else. A yes that is surely one has a word in
// it that is not, or what the button says.
func TestAYesThatIsMeant(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		button, said string
		want         bool
	}{
		{"Send", "yes", true},
		{"Send", "Yes, please.", true},
		{"Send", "okay, yes", true},
		{"Send", "go ahead", true},
		{"Send", "yeah do it", true},
		{"Send", "please do", true},
		{"Send", "send", true},
		{"Send", "Yeah. Send it.", true},
		{"Send message to Lee", "ok send it", true},
		{"📨 Send", "send it", true},
		{"Allow Mail", "sure, allow it", true},
		{"Pay $4.99", "pay", true},
		{"Send", "okay", false},
		{"Send", "OK.", false},
		{"Send", "yeah", false},
		{"Send", "yep, sure thing", false},
		{"Send", "that's fine", false},
		{"Send", "alright", false},
		{"Send", "you can", false},
		{"Send", "resend", false},
		{"Allow Mail", "of course", false},
		{"No", "okay", false},
		{"", "okay", false},
		{"OK", "okay", false},
		{"OK", "OK", false},
		{"OK", "okay, yes", true},
		{"Press ⌘⌫", "press it", false},
		{"Press ⌘⌫", "okay press", false},
		{"Press ⌘⌫", "yes", true},
		{"Press return", "press return", false},
		{"Press", "press", false},
		{"Pressure", "pressure", true},
	} {
		if got := Meant(c.said, c.button); got != c.want {
			t.Errorf("a button called %q, they say %q: %v, want %v", c.button, c.said, got, c.want)
		}
	}
}

func TestAYesIsNothingButAYes(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		button, said string
		want         bool
	}{
		{"Send", "yes", true},
		{"Send", "y", true},
		{"Send", "Yes, send it.", true},
		{"Send", "send it", true},
		{"Send", "ok go ahead", true},
		{"Send", "yes please", true},
		{"Send", "Yeah. Send it now", true},
		{"Send", "sure, go ahead and send it, thanks", true},
		{"Send message to Lee", "send it", true},
		{"Send", "please send it", true},
		{"Allow", "yes, you can", true},
		{"Allow", "that's fine", true},
		{"Open", "yes open that", true},
		{"Move to Trash", "move to trash", true},
		{"📨 Send", "send it", true},
		{"Allow Mail", "allow mail", true},
		{"Allow Mail", "allow it", true},
		{"Allow Mail", "allow the camera", false},
		{"No", "yes", true},
		{"Cancel", "yes, please", true},

		{"Open", "open the Downloads folder", false},
		{"Send", "send a mail to Priya", false},
		{"Send", "yes but make it Saturday", false},
		{"Send", "ok what is the weather", false},
		{"Press", "press the other one", false},
		{"Send", "sure is cold today", false},
		{"the", "the build is red", false},
		{"Delete", "delete the other one", false},
		{"Send", "no", false},
		{"Send", "why", false},
		{"Send", "x and y", false},
		{"No", "no", false}, // a button may be called anything
		{"Stop", "stop", false},
		{"Cancel", "cancel it", false},
		{"Not now", "not now", false},
		{"Forget", "forget it", false}, // it stays as it is
		{"Forget This Network", "forget it, thanks", false},
		{"Leave group", "leave it alone", false},
		{"Leave", "leave that", false},
		{"Leave group", "leave it okay", false},
		{"Leave group", "leave this okay", false},
		{"Leave group", "leave this, yes", false},
		{"Leave group", "leave this, leave this", false},
		{"Leave group", "leave this, leave", false},
		{"Leave group", "leave it leave it okay", false},
		{"Forget This Network", "forget this, forget this", false},
		{"Drop", "drop that, drop that please", false},
		{"Forget", "forget it yeah", false},
		{"Forget This Network", "yes, forget this please", false},
		{"Drop table", "drop it", false},
		{"Forget This Network", "forget this network", true},
		{"Leave group", "leave group, please", true},
		{"Send", "don't send it", false},
		{"", "", false},
		{"Send", "", false},
	} {
		if got := Yes(c.said, c.button); got != c.want {
			t.Errorf("a button called %q, they say %q: %v, want %v", c.button, c.said, got, c.want)
		}
	}
}

func TestPrivateWindowsAreKnownByTheirTitle(t *testing.T) {
	t.Parallel()

	for title, want := range map[string]bool{
		"New Tab - Google Chrome (Incognito)":                 true,
		"Private Browsing":                                    true,
		"Bank — Private Browsing":                             true,
		"Shop - [InPrivate] - Microsoft Edge":                 true,
		"Private Browsing on the Mac":                         true, // it cannot tell, so it keeps out
		"Neuer Tab - Google Chrome (Inkognito)":               true,
		"Boutique — Navigation privée":                        true,
		"Bank — Mozilla Firefox Private Browsing":             true,
		"银行 - Google Chrome (无痕模式)":                           true,
		"新しいタブ - Google Chrome (シークレット モード)":                  true,
		"Nuova scheda - Google Chrome (in incognito)":         true,
		"银行 - Google Chrome（无痕模式）":                            true,
		"새 탭 - Chrome (시크릿)":                                  true,
		"Navigation privée - Google Chrome":                   true,
		"은행 — Mozilla Firefox 사생활 보호 모드":                      true,
		"Banco — Mozilla Firefox Navegação privativa":         true,
		"Bank — Mozilla Firefox (Tryb prywatny)":              true,
		"Banque — Navigation privée de Mozilla Firefox":       true,
		"Navigazione privata - Google Chrome":                 true,
		"Bank - Privater Modus von Mozilla Firefox":           true,
		"Navigation privée - Wikipédia - Google Chrome":       false,
		"Navigazione privata: la guida - Google Chrome":       false,
		"Privater Modus von Mozilla Firefox erklärt - Chrome": false,
		"シークレット モードとは - Google Chrome":                        false,
		"What people do in incognito - Google Chrome":         false,

		"Was ist Inkognito? - Chrome":       false,
		"Private equity explained":          false,
		"How incognito mode works - Chrome": false,
		"Inbox":                             false,
		"":                                  false,
	} {
		if got := private(screen.View{{Kind: screen.Window, Name: title}}); got != want {
			t.Errorf("window %q private: %v, want %v", title, got, want)
		}
	}
}

// Return in a box that looks something up sends nothing to anyone, so it goes
// free. That is for what is surely called so. Whether a box may read along as it
// is typed in is asked the other way round.
func TestABoxToSearchInIsKnownByItsWholeName(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		kind       screen.Kind
		name       string
		surely, be bool
	}{
		{screen.Search, "Search", true, true},
		{screen.Field, "Search", true, true},
		{screen.Field, "🔍 Search Wikipedia", true, true},
		{screen.Field, "Address and search bar", true, true},
		{screen.Field, "Go to folder", true, true},
		{screen.Field, "Type to search", true, true},
		{screen.Field, "Enter search term", true, true},

		{screen.Field, "Message #search", false, true},
		{screen.Search, "Message #search", false, true},
		{screen.Field, "Reply to Find Team", false, true},
		{screen.Field, "Callback URL", false, true},
		{screen.Field, "Comment on my search", false, true},
		{screen.Field, "Message", false, false},
		{screen.Document, "Search", false, false}, // a page may call any box so, and this one is for long text
	} {
		f := screen.Item{Kind: c.kind, Name: c.name}
		if looksUp(f) != c.surely || mayLookUp(f) != c.be {
			t.Errorf("%s %q: surely %v, maybe %v; want %v, %v", c.kind, c.name, looksUp(f), mayLookUp(f), c.surely, c.be)
		}
	}
}
