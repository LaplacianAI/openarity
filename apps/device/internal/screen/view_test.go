package screen

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// it is an item that can be seen and used, in the item at parent.
func it(parent int, k Kind, name string) Item {
	return Item{Kind: k, Name: name, Parent: parent, Enabled: true, W: 9, H: 9}
}

// says is some text, in the item at parent.
func says(parent int, text string) Item {
	return Item{Kind: Text, Value: text, Parent: parent, W: 9, H: 9}
}

func with(t Item, change func(*Item)) Item {
	change(&t)
	return t
}

func labels(all []Item, _ Fit) string {
	var out []string
	for _, t := range all {
		out = append(out, t.Label())
	}
	return strings.Join(out, "|")
}

func greyed(t Item) Item { t.Enabled = false; return t }

// A name may fit one item, several or none. Which of several is meant is never
// guessed here, and a name is only ever matched in whole words.
func TestANameGivesEveryItemItFits(t *testing.T) {
	t.Parallel()

	mail := New([]Item{
		it(-1, Window, "Mail"), it(0, Button, "Reply"), it(0, Button, "Reply all"), it(0, Button, "Forward to Dana"), it(0, Button, "Book flight"),
		it(0, Button, "Archive"), it(0, Row, "a"), it(6, Button, "Archive"), it(0, Field, "Subject"), it(0, Document, "Message"), it(0, Button, "…"),
		it(0, Button, "Send [now]"),
	})
	for _, c := range []struct {
		name      string
		takesText bool
		want      string
	}{
		{"reply", false, "Reply"},
		{"Reply all…", false, "Reply all"},
		{"dana", false, "Forward to Dana"},
		{"forward", false, "Forward to Dana"},
		{"archive", false, "Archive|Archive"}, // for whoever asks to tell apart
		{"rep", false, ""},
		{"OK", false, ""}, // it is in "Book"
		{"…", false, "…"},
		{"...", false, "…"},
		{"", false, ""},
		{"Send (now)", false, "Send [now]"}, // as the list shows it
		{"Send", false, "Send [now]"},
		{"Message", true, "Message"},
		{"Message", false, ""},
		{"Reply", true, ""},
		{"Publish", false, ""},
	} {
		if got := labels(mail.Named(c.name, c.takesText)); got != c.want {
			t.Errorf("%q (to type: %v) is %q, want %q", c.name, c.takesText, got, c.want)
		}
	}
}

// A name that fits is not enough. It has to be sure, and to mean the same: one
// sign or one word before it may make it the opposite.
func TestHowSurelyANameFits(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, label string
		want        Fit
	}{
		{"Reply", "reply", Whole},
		{"To", "To:", Whole},
		{"Re send", "Re-send", Whole},
		{"Don't save", "Don’t Save", Whole},
		{"résumé.pdf", "Re\u0301sume\u0301.pdf", Whole},
		{"Add", "+ Add", Whole},
		{"Zoom +", "Zoom +", Whole},
		{"Zoom -", "Zoom −", Whole}, // a minus of its own
		{"Inbox", "Inbox - 3 unread", Start},
		{"Save", "Save ⌘S", Start},
		{"Pay", "Pay $20", Start},
		{"Zoom", "Zoom +", Start},
		{"Next", "Next >", Start},
		{"Reply", "💬 Reply", Whole},
		{"Delete", "🗑\ufe0f Delete", Whole}, // the bin as an emoji
		{"Yes", "👍🏽 Yes", Whole},
		{"👍 Yes", "👍 Yes!", Whole},
		{"Delete", "Delete 🗑", Start},
		{"Créer", "Créer un compte", Start},
		{"Invoice", "Invoice No. 12", Start},
		{"Sign in", "Sign in without a password", Start},
		{"Save", "Save, do not send", Start},
		{"Do not disturb", "Do not disturb", Whole},
		{"Don't", "Don't delete", Start},
		{"Dana Kim", "unread, Dana Kim, 10:12", Within},
		// What denies in one sentence says nothing of the next.
		{"Sign up", "Don't have an account? Sign up", Within},
		{"Retry", "Can't connect. Tap to Retry", Within},
		{"Delete account", "No longer need it? Delete account", Within},
		{"Reload", "No connection – Reload", Within},
		{"फिर से", "कनेक्ट नहीं हुआ। फिर से कोशिश करें", Within},
		{"Antwoord", "Antwoord. Niet nu", Start},
		// Nor does a picture of what the name itself says.
		{"Block", "🚫 Block", Whole},
		{"Block user", "🚫\ufe0f Block user", Whole},
		{"Stop", "⛔ Stop", Whole},
		{"Don't allow", "🚫 Don’t Allow", Whole},

		{"Zoom +", "Zoom -", None},
		{"Zoom +", "Zoom", None},
		{"-1", "+1", None},
		{"C#", "C++", None},
		{"$10", "£10", None},
		{"Sort ↑", "Sort ↓", None},
		{"Zoom +", "Zoom - out", None},
		{"Delete", "Do not delete", None},
		{"Save", "Don’t save", None},
		{"Subscription", "Cancel subscription", None},
		{"削除", "削除しない", None}, // "do not delete"
		{"löschen", "Nicht löschen", None},
		{"நீக்கு", "நீக்கு வேண்டாம்", None}, // the same, said after it
		{"Verwijder", "Verwijder niet", None},
		{"Delete", "Do not automatically delete", None},
		{"Delete", "Never ask me to delete", None},
		{"Delete", "Are you sure? Do not delete", None},
		{"Delete", "Never let v2.0 delete", None}, // its dot ends no sentence
		{"Delete", "🚫 Delete", None},
		{"Delete", "⛔️ 🗑 Delete", None},
		{"Stop", "🚫 Don't stop", None},
		{"🚫 Delete", "🚫 Delete", Whole},
		{"Password", "Sign in without a password", None},
		{"Vote 👎", "Vote 👍", None},
		{"👎 Vote", "👍 Vote", None},
		{"Next >", "Next <", None},
		{"Delete", "Undelete", None},
	} {
		if got := newName(c.name).fits(c.label); got != c.want {
			t.Errorf("%q fits %q: %d, want %d", c.name, c.label, got, c.want)
		}
	}
}

// Send is greyed out until something is typed. "Send and archive" is not what
// was meant, however well it fits what is left.
func TestWhatIsGreyedOutIsNotTakenForAnother(t *testing.T) {
	t.Parallel()

	v := New([]Item{it(-1, Window, "Mail"), greyed(it(0, Button, "Send")), it(0, Button, "Send and archive")})
	if got, fit := v.Named("Send", false); len(got) != 0 || fit != None {
		t.Errorf("Send is %q (%d) while it is greyed out", labels(got, fit), fit)
	}
	if got, fit := v.Named("Send and", false); labels(got, fit) != "Send and archive" || fit != Start {
		t.Errorf("Send and is %q (%d)", labels(got, fit), fit)
	}
	if got, ok := v.List().Pick(1, "Send"); ok {
		t.Errorf("number 1, taken for Send, is %q", got.Name)
	}
	if _, ok := v.List().Pick(1, "Send and archive"); !ok {
		t.Error("number 1 is not found by its own name")
	}
}

// What an agent calls a field that has no name can only mean the one there is.
// One that has a name is not taken for another, and never a password's.
func TestOnlyAFieldWithNoNameIsMeantByAnyName(t *testing.T) {
	t.Parallel()

	for what, c := range map[string]struct {
		fields []Item
		want   string
	}{
		"one with no name":     {[]Item{it(0, Document, "")}, "text field"},
		"one with a name":      {[]Item{it(0, Field, "Search mail")}, ""},
		"two with no name":     {[]Item{it(0, Document, ""), it(0, Field, "")}, ""},
		"a password's":         {[]Item{it(0, Password, "")}, ""},
		"a password with none": {[]Item{it(0, Password, ""), it(0, Field, "")}, ""},
	} {
		v := New(append([]Item{it(-1, Window, "Chat")}, c.fields...))
		if got := labels(v.Named("the message box", true)); got != c.want {
			t.Errorf("%s is %q, want %q", what, got, c.want)
		}
	}
}

// rows is a list whose rows have the texts given and a Delete each.
func rows(all ...[]string) View {
	items := []Item{it(-1, Window, "Invoices")}
	for i, cells := range all {
		y := float64(i * 20)
		row := len(items)
		items = append(items, with(it(0, Row, ""), func(r *Item) { r.Y = y }))
		for _, c := range cells {
			items = append(items, says(row, c))
		}
		items = append(items, with(it(row, Button, "Delete"), func(b *Item) { b.Y = y }), with(it(row, Field, "Note"), func(f *Item) { f.Y = y }))
	}
	return New(items)
}

func deletes(v View) (out []Item) {
	for _, t := range v {
		if t.Name == "Delete" {
			out = append(out, t)
		}
	}
	return out
}

// A list goes on while an agent thinks. The Delete it chose is found where its
// row is now, and when the row went, or says something else, it is not found:
// another row's in its place could not be taken back.
func TestAnItemIsFoundAgainInItsOwnRowOrNotAtAll(t *testing.T) {
	t.Parallel()

	acme10, acme20 := []string{"Acme", "£10"}, []string{"Acme", "£20"}
	was := rows(acme10, acme20)
	for what, c := range map[string]struct {
		now  View
		of   int // which Delete it was, from 0
		want string
	}{
		"nothing changed":          {rows(acme10, acme20), 1, "Acme, £20"},
		"a row came before it":     {rows([]string{"New Ltd", "£5"}, acme10, acme20), 1, "Acme, £20"},
		"the row before it went":   {rows(acme20), 1, "Acme, £20"},
		"its own row went":         {rows(acme20), 0, ""},
		"its row says another sum": {rows([]string{"Acme", "£11"}, acme20), 0, ""},
	} {
		got, ok := c.now.Again(deletes(was)[c.of])
		if ok != (c.want != "") || got.Of != c.want {
			t.Errorf("%s: found that of %q (%v), want %q", what, got.Of, ok, c.want)
		}
	}

	// Rows nothing tells apart: the second of two is found while there are two.
	twins := rows([]string{"Untitled"}, []string{"Untitled"})
	if got, ok := rows([]string{"Untitled"}, []string{"Untitled"}).Again(deletes(twins)[1]); !ok || got.Y != 20 {
		t.Errorf("the second of two alike is found at %v (%v), want at 20", got.Y, ok)
	}
	for i, twin := range deletes(twins) {
		if _, ok := rows([]string{"Untitled"}).Again(twin); ok {
			t.Errorf("one of two alike went, nobody knows which, and what is left was taken for number %d", i+1)
		}
	}

	gone := rows(acme10)
	gone[4].Enabled = false
	if _, ok := gone.Again(deletes(rows(acme10))[0]); ok {
		t.Error("one that is greyed out was found as if it could be used")
	}
	made := it(0, Button, "Delete") // by no view, so nobody knows which it is
	if _, ok := (View{it(-1, Window, "Files"), made}).Again(made); ok {
		t.Error("an item of no view was found in one")
	}
}

// What is typed in a field of a row, and the button that can be pressed since,
// make no other row of it. A star does: it may be all that tells two apart.
func TestWhatIsTypedInARowMakesNoOtherRowOfIt(t *testing.T) {
	t.Parallel()

	row := func(note string, star State) View {
		return New([]Item{
			it(-1, Window, "Invoices"), it(0, Row, ""), says(1, "Acme"),
			with(it(1, Field, "Note"), func(f *Item) { f.Value = note }),
			with(it(1, Button, "Save"), func(b *Item) { b.Enabled = note != "" }),
			with(it(1, Checkbox, "Star"), func(b *Item) { b.State = star }),
		})
	}
	was := row("", Off)
	if got, ok := row("paid", Off).Again(was[3]); !ok || got.Value != "paid" {
		t.Errorf("the field, once typed in, is %+v (%v)", got, ok)
	}
	if _, ok := row("", On).Again(was[3]); ok {
		t.Error("it is found in a row with a star, and had none")
	}
}

// Many lists on the web are no rows to a program, just names and buttons one
// after the other. A Delete is known there by what stands around it.
func TestAnItemOfAListWithoutRowsIsFoundByItsNeighbours(t *testing.T) {
	t.Parallel()

	const after, before, linked, twice = "a name and its button", "a button and its name", "a link and its button", "with a word they share"
	list := func(kind, clock string, names ...string) View {
		items := []Item{it(-1, Window, "Team"), it(0, Page, "Team"), says(1, clock), says(1, "Members")}
		for i, n := range names {
			button := with(it(1, Button, "Delete"), func(b *Item) { b.Y = float64(i) })
			switch kind {
			case before:
				items = append(items, button, says(1, n))
			case linked: // a link holds its text once more
				items = append(items, it(1, Link, n), says(len(items), n), button)
			case twice:
				items = append(items, says(1, n), says(1, "Admin"), it(1, Button, "Edit"), button)
			default:
				items = append(items, says(1, n), button)
			}
		}
		return New(append(items, it(1, Button, "Invite"), with(it(1, Field, "Search members"), func(f *Item) { f.Y = 99 })))
	}
	for _, kind := range []string{after, before, linked, twice} {
		was := list(kind, "10:41", "Alice", "Bob")
		alice, bob := deletes(was)[0], deletes(was)[1]
		for what, now := range map[string]View{"it moved up": list(kind, "10:41", "Bob", "Carol"), "it is alone": list(kind, "10:41", "Bob")} {
			if got, ok := now.Again(alice); ok {
				t.Errorf("%s: %s went and the Delete at %v was taken for it", kind, "Alice", got.Y)
			}
			if got, ok := now.Again(bob); ok && got.Y != 0 {
				t.Errorf("%s, %s: the Delete of Bob is the one at %v", kind, what, got.Y)
			}
		}
		if got, ok := list(kind, "10:42", "Alice", "Bob").Again(bob); !ok || got.Y != 1 {
			t.Errorf("%s: a clock went on and the Delete of Bob is lost", kind)
		}
		if got, ok := list(kind, "10:41", "Zoe", "Alice", "Bob").Again(bob); !ok || got.Y != 2 {
			t.Errorf("%s: one more came first and the Delete of Bob is lost", kind)
		}
	}
	// Whatever is written above the one box there, it is that box.
	was := list(after, "10:41", "Alice")
	if got, ok := list(after, "10:42", "Alice", "Bob", "Carol").Again(was[len(was)-1]); !ok || got.Y != 99 {
		t.Errorf("a box with a name of its own is lost: %+v (%v)", got, ok)
	}
	chat := func(box Item, said ...string) View {
		items := []Item{it(-1, Window, "Chat")}
		for _, s := range said {
			items = append(items, says(0, s))
		}
		return New(append(items, says(0, "Message"), box))
	}
	for what, box := range map[string]Item{"with a name that stands beside it too": it(0, Document, "Message"), "with no name": it(0, Document, "")} {
		was := chat(box, "Hi")
		if _, ok := chat(box, "Hi", "Are you there?").Again(was[len(was)-1]); !ok {
			t.Errorf("a box %s is lost once someone writes", what)
		}
	}
	// Two links of one name, that lead to two places.
	link := func(to string) View {
		return New([]Item{it(-1, Window, "Shop"), with(it(0, Link, "Edit"), func(l *Item) { l.To = to })})
	}
	if _, ok := link("/orders/2").Again(link("/orders/1")[1]); ok {
		t.Error("a link that leads elsewhere now was taken for the one there was")
	}
}

// entries are ways a program may show a list that it does not call one. Each
// adds an entry to a page and says where its Delete is.
var entries = map[string]func(items []Item, name, role string) ([]Item, int){
	"a name first": func(items []Item, name, _ string) ([]Item, int) {
		return append(items, says(1, name), it(1, Button, "Delete")), len(items) + 1
	},
	"a name last": func(items []Item, name, _ string) ([]Item, int) {
		return append(items, it(1, Button, "Delete"), says(1, name)), len(items)
	},
	"with a word they share": func(items []Item, name, role string) ([]Item, int) {
		return append(items, says(1, name), says(1, role), it(1, Button, "Edit"), it(1, Button, "Delete")), len(items) + 3
	},
	"in a group, as a link that holds its text": func(items []Item, name, role string) ([]Item, int) {
		n := len(items)
		return append(items, Item{Kind: Group, Parent: 1, W: 9, H: 9}, it(n, Link, name), says(n+1, name), says(n, role), it(n, Button, "Delete")), n + 4
	},
	"between other buttons": func(items []Item, name, role string) ([]Item, int) {
		return append(items, it(1, Button, "Edit"), says(1, role), says(1, name), it(1, Button, "Delete"), it(1, Button, "Share")), len(items) + 3
	},
	"named only by a hint": func(items []Item, name, _ string) ([]Item, int) {
		return append(items, it(1, Button, "Delete"), with(it(1, Checkbox, "Pick"), func(c *Item) { c.Hint = name })), len(items)
	},
	"far from its name": func(items []Item, name, role string) ([]Item, int) {
		items = append(items, says(1, name), it(1, Heading, "Actions"), says(1, role))
		for i := range 20 {
			items = append(items, it(1, Button, fmt.Sprint("Action ", i)))
		}
		return append(items, it(1, Button, "Delete")), len(items)
	},
	"beside a row and not in it": func(items []Item, name, role string) ([]Item, int) {
		n := len(items)
		return append(items, it(1, Row, ""), says(n, role), says(n, name), it(1, Button, "Delete")), n + 3
	},
	"with more or less to say": func(items []Item, name, _ string) ([]Item, int) {
		items = append(items, says(1, name))
		for _, s := range []string{"Owner", "Member", "Since May", "Paid", "Away"}[:int(name[len(name)-1])%6] {
			items = append(items, says(1, s))
		}
		return append(items, it(1, Button, "Delete")), len(items)
	},
	"in rows, named by what a field holds": func(items []Item, name, role string) ([]Item, int) {
		n := len(items)
		return append(items, it(1, Row, ""), says(n, role), with(it(n, Field, "Name"), func(f *Item) { f.Value = name }), it(n, Button, "Delete")), n + 3
	},
	"named by what a field holds": func(items []Item, name, _ string) ([]Item, int) {
		return append(items, with(it(1, Field, "Email"), func(f *Item) { f.Value = name }), it(1, Button, "Delete")), len(items) + 1
	},
	"under a heading each": func(items []Item, name, role string) ([]Item, int) {
		n := len(items)
		return append(items, it(1, Heading, name), it(1, Row, ""), says(n+1, role), it(n+1, Button, "Delete")), n + 3
	},
	"in rows": func(items []Item, name, role string) ([]Item, int) {
		n := len(items)
		return append(items, it(1, Row, ""), says(n, role), says(n, name), it(n, Button, "Delete")), n + 3
	},
}

// However a list is shown and whatever comes and goes in it, one entry's
// Delete is never taken for another's. That it is found at all is worth less,
// but it should be, as long as what stands around it is the same.
func TestTheDeleteOfAnotherEntryIsNeverTaken(t *testing.T) {
	t.Parallel()

	r := rand.New(rand.NewPCG(1, 2)) // #nosec G404 -- a test that is the same each time
	for what, add := range entries {
		show := func(names []string) (v View, of map[int]string) {
			items := []Item{it(-1, Window, "Team"), it(0, Page, "Team"), says(1, "Members")}
			of = map[int]string{}
			for _, n := range names {
				var at int
				items, at = add(items, n, []string{"Admin", "Member"}[len(n)%2])
				of[at] = n
			}
			return New(append(items, it(1, Button, "Invite"))), of
		}
		found, lost := 0, 0
		for next := range 200 {
			var names []string
			for i := range 1 + r.IntN(6) {
				names = append(names, "Alice Bob Carol Dave Erin Frank"[i*5:][:3+r.IntN(2)])
			}
			now := slices.Clone(names)
			for range 1 + r.IntN(2) {
				if at := r.IntN(len(now) + 1); at < len(now) && r.IntN(2) == 0 {
					now = slices.Delete(now, at, at+1)
				} else {
					now = slices.Insert(now, at, fmt.Sprint("Zoe", next%(9+r.IntN(90)), at))
				}
			}
			before, whose := show(names)
			after, whoseNow := show(now)
			for i, name := range whose {
				switch got := after.Place(before[i]); {
				case got < 0 && slices.Contains(now, name):
					lost++
				case got < 0:
				case whoseNow[got] != name:
					t.Fatalf("%s: %q became %q, and the Delete of %s is that of %s", what, names, now, name, whoseNow[got])
				default:
					found++
				}
			}
		}
		if found < lost {
			t.Errorf("%s: %d were found again and %d were not", what, found, lost)
		}
	}
}

// Things go on beside a list that have nothing to do with it, and what the
// person fills in is their own doing. Neither loses an item.
func TestWhatGoesOnBesideAListLosesNothing(t *testing.T) {
	t.Parallel()

	form := func(clock, first, wait string) View {
		return New([]Item{
			it(-1, Window, "Team"), says(0, clock), it(0, Heading, "Members"),
			it(0, Field, "First"), it(0, Field, "Last"), it(0, Button, "Remove"),
			with(it(0, Field, "First"), func(f *Item) { f.Value = first }), it(0, Field, "Last"), it(0, Button, "Remove"),
			it(0, Field, "First"), it(0, Field, "Last"), it(0, Button, "Remove"),
			says(0, clock), it(0, Button, "Resend"), says(0, "Resend the code in "+wait),
		})
	}
	was := form("12:00", "", "30s")
	for what, now := range map[string]View{
		"a clock goes on":        form("12:01", "", "30s"),
		"a field is filled":      form("12:00", "Dana", "30s"),
		"a wait counts down":     form("12:00", "", "9 seconds"),
		"all of it, at midnight": form("0:01", "Dana", "0:09"),
	} {
		from := was
		if what == "all of it, at midnight" {
			from = form("23:59", "", "30s")
		}
		for i, t2 := range from {
			if t2.Kind.Usable() && now.Place(t2) != i {
				t.Errorf("%s, and %s %q, item %d, is found at %d", what, t2.Kind, t2.Label(), i, now.Place(t2))
			}
		}
	}
	// Entries may be long or short. What the next but one says is not of this one.
	list := func(second string) View {
		del := it(0, Button, "Delete")
		return New([]Item{
			it(-1, Window, "Team"), says(0, "Alice"), says(0, "Admin"), says(0, "since May"), del, says(0, second), del, says(0, "Carol"), del, says(0, "Dave"), del,
		})
	}
	if got := list("Rob").Place(list("Bob")[10]); got != 10 {
		t.Errorf("another entry changed, and the Delete of Dave is found at %d", got)
	}
	// Another hour, or another text in a field, is not the same thing going on.
	// It is when that text was typed in that very field.
	dana, lee := form("12:00", "Dana", "30s"), form("12:00", "Lee", "30s")
	if form("14:00", "Dana", "30s").Place(dana[13]) >= 0 {
		t.Error("two hours went by beside Resend, and it is found all the same")
	}
	if lee.Place(dana[8]) >= 0 {
		t.Error("the Remove of Dana is found where Lee is")
	}
	if got := lee.Place(dana[8], Typed{dana[4], "Friday"}, Typed{dana[6], "Lee"}); got != 8 {
		t.Errorf("Lee was typed in place of Dana, and the Remove is found at %d", got)
	}
	if lee.Place(dana[8], Typed{dana[3], "Lee"}) >= 0 {
		t.Error("Lee was typed in another First, and the Remove of Dana is found where Lee is")
	}
}

// What is typed in one entry says nothing of the others.
func TestWhatIsTypedIsInItsOwnField(t *testing.T) {
	t.Parallel()

	people := func(emails ...string) View {
		items := []Item{it(-1, Window, "Team")}
		for _, e := range emails {
			items = append(items, with(it(0, Field, "Email"), func(f *Item) { f.Value = e }), it(0, Button, "Remove"))
		}
		return New(items)
	}
	was := people("a@x.io", "b@x.io")
	typed := Typed{was[1], "New@x.io"}
	now := people("new@x.io", "b@x.io")
	for _, i := range []int{2, 4} {
		if got := now.Place(was[i], typed); got != i {
			t.Errorf("the Remove at %d is found at %d", i, got)
		}
	}
	if got := people("new@x.io").Place(was[4], typed); got >= 0 {
		t.Errorf("its entry went, and the Remove of the one typed in is taken for it, at %d", got)
	}
}

// A person writes on, and a program puts its own signs in what is typed. The
// Send beside it is the same one, unless another text stands there.
func TestAButtonBesideATextIsFoundWhileItIsWritten(t *testing.T) {
	t.Parallel()

	mail := func(k Kind, text string) View {
		return New([]Item{it(-1, Window, "Mail"), with(it(0, k, "Message"), func(d *Item) { d.Value = text }), it(0, Button, "Send")})
	}
	for _, c := range []struct {
		in         Kind
		was, typed string
		now        string
		found      bool
	}{
		{in: Document, was: "", now: "Hello", found: true},
		{in: Document, was: "Hello Dana", now: "Hello Dana, see you on Friday", found: true},
		{in: Document, was: "Hello", typed: `It's "done" -- see you`, now: "It’s “done” — see you\n\nSent from my Mac", found: true},
		{in: Document, was: "Hello Dana", now: "Hello Bob"},
		{in: Document, was: "Room 1", now: "Room 12"},
		{in: Document, was: "Pay Bob 10", now: "Pay Bob 10.50"},
		{in: Document, was: "Pay Bob 10", now: "Pay Bob 10%"},
		{in: Document, was: "Pay Bob 10", now: "Pay Bob 10 000"},
		{in: Document, was: "Pay Bob 10", now: "Pay Bob 10, and Dana 5", found: true},
		{in: Document, was: "Pay Bob", now: "Pay Bob 10", found: true},
		{in: Document, was: "We write C", now: "We write C#"},
		{in: Document, was: "Hello", typed: `She said "hallo"`, now: "She said „hallo“", found: true},
		{in: Document, was: "Hello", typed: `Ha detto "sì"`, now: "Ha detto «sì»", found: true},
		{in: Document, was: "Hello", typed: `Elle dit "oui" !`, now: "Elle dit «\u00a0oui\u00a0»\u00a0!", found: true},
		{in: Document, was: "Hello", typed: "It is **done**, see `a.go`", now: "It is done, see a.go", found: true},
		{in: Document, was: "Pay -5", now: "Pay 5"},
		{in: Document, was: "- Milk\n- Eggs", now: "• Milk • Eggs • Rice", found: true},
		{in: Document, was: "Hello", typed: "It is done", now: "Is it done?"},
		{in: Field, was: "", now: "Hello", found: true},
		{in: Field, was: "Hello", typed: "Done", now: "done", found: true},
		{in: Field, was: "Hello", now: "Hello Dana"},
	} {
		was := mail(c.in, c.was)
		var typed []Typed
		if c.typed != "" {
			typed = append(typed, Typed{was[1], c.typed})
		}
		if _, ok := mail(c.in, c.now).Again(was[2], typed...); ok != c.found {
			t.Errorf("%s: %q, typed %q, then %q: found %v", c.in, c.was, c.typed, c.now, ok)
		}
	}
}

// Where a list ends nothing says where the entry does, and the first may have
// more to say than any other: only what all of it says tells whose Remove it is.
func TestTheEndsOfAListAreKnownByAllTheyMaySay(t *testing.T) {
	t.Parallel()

	remove := it(0, Button, "Remove")
	var rights []Item
	for i := range 12 {
		rights = append(rights, says(0, fmt.Sprint("Right ", i)))
	}
	for what, c := range map[string]struct{ more, others []Item }{
		"a word more":                {more: []Item{says(0, "Owner")}},
		"a heading in it":            {more: []Item{says(0, "Owner"), it(0, Heading, "Pending invite")}},
		"seven texts, the name last": {more: rights[:6]},
		"as long as the others":      {more: rights, others: rights},
	} {
		list := func(first string) View {
			items := append([]Item{it(-1, Window, "Team"), says(0, first)}, c.more...)
			items = append(items, says(0, "Member"), remove)
			for _, name := range []string{"bob", "carol"} {
				items = append(append(items, says(0, name), says(0, "Member")), c.others...)
				items = append(items, remove)
			}
			return New(items)
		}
		last := func(name string) View { // the same, with each button first
			items := append([]Item{it(-1, Window, "Team"), remove, says(0, "Member"), says(0, "bob")}, c.others...)
			items = append(items, remove, says(0, "Member"))
			return New(append(append(items, c.more...), says(0, name)))
		}
		first, at := 3+len(c.more), 4+len(c.others)
		if got := list("zed").Place(list("alice")[first]); got >= 0 {
			t.Errorf("%s: the Remove of zed, at %d, is taken for that of alice", what, got)
		}
		if got := list("alice").Place(list("alice")[first]); got != first {
			t.Errorf("%s: nothing changed, and the Remove of alice is found at %d", what, got)
		}
		if got := last("zed").Place(last("alice")[at]); got >= 0 {
			t.Errorf("%s: the Remove of zed, at %d, is taken for that of alice, the last", what, got)
		}
	}
}

// What tells two entries apart may be little, and look like something that
// changes by itself.
func TestALittleDifferenceIsAnotherEntry(t *testing.T) {
	t.Parallel()

	one := func(items ...Item) View { return New(append([]Item{it(-1, Window, "Shop")}, items...)) }
	del := it(0, Button, "Delete")
	for what, c := range map[string]struct{ was, now View }{
		"a story of a wait":  {one(says(0, strings.Repeat("It went on. ", 30)+"Closing in 9 seconds."), del), one(says(0, strings.Repeat("It went on. ", 30)+"Closing in 8 seconds."), del)},
		"a decade of starts": {one(says(0, "Trends starting in 80s"), del), one(says(0, "Trends starting in 90s"), del)},
		"a box about her":    {one(it(0, Dialog, ""), says(1, "Deleting Alice Smith in 10s"), it(1, Button, "Delete")), one(it(0, Dialog, ""), says(1, "Deleting Bob Jones in 10s"), it(1, Button, "Delete"))},
		"a wait for him":     {one(says(0, "Sending to Mom in 9s"), del), one(says(0, "Sending to Boss in 9s"), del)},
		"a decade, alone":    {one(says(0, "Hits in 80s"), del), one(says(0, "Hits in 90s"), del)},
		"one in brackets":    {one(says(0, "Hits (80s)"), del), one(says(0, "Hits (90s)"), del)},
		"a house":            {one(it(0, Heading, "12 Oak Road"), it(0, Row, "Kitchen"), it(2, Button, "Delete")), one(it(0, Heading, "14 Oak Road"), it(0, Row, "Kitchen"), it(2, Button, "Delete"))},
		"a copy of a sheet":  {one(it(0, Heading, "Budget (1)"), it(0, Row, "Rent"), it(2, Button, "Delete")), one(it(0, Heading, "Budget (2)"), it(0, Row, "Rent"), it(2, Button, "Delete"))},
		"decades":            {one(says(0, "Mix 70s"), del, says(0, "Mix 80s"), del), one(says(0, "Mix 80s"), del, says(0, "Mix 90s"), del)},
		"models":             {one(says(0, "iPhone 5s"), del), one(says(0, "iPhone 6s"), del)},
		"alarms":             {one(says(0, "7:00"), del, says(0, "7:01"), del, says(0, "7:02"), del), one(says(0, "7:01"), del, says(0, "7:02"), del, says(0, "7:03"), del)},
		"a section":          {one(it(0, Heading, "staging"), it(0, Row, "db"), it(2, Button, "Delete")), one(it(0, Heading, "production"), it(0, Row, "db"), it(2, Button, "Delete"))},
		"a box with a list":  {one(it(0, Dialog, "Delete these?"), it(1, Row, ""), says(2, "a.pdf"), it(1, Button, "Delete")), one(it(0, Dialog, "Delete these?"), it(1, Row, ""), says(2, "b.pdf"), it(1, Button, "Delete"))},
		"a field, one entry": {one(with(it(0, Field, "Email"), func(f *Item) { f.Value = "a@x.io" }), del), one(with(it(0, Field, "Email"), func(f *Item) { f.Value = "b@x.io" }), del)},
	} {
		for i, was := range c.was {
			if was.Name == "Delete" {
				if got := c.now.Place(was); got >= 0 {
					t.Errorf("%s: the Delete at %d is taken to be the one at %d", what, i, got)
				}
				break
			}
		}
	}
}

// A box asks about one thing, and the next one like it about another.
func TestAButtonInABoxIsThatOfWhatTheBoxAsks(t *testing.T) {
	t.Parallel()

	box := func(asks string, files ...string) View {
		items := []Item{it(-1, Window, "Files"), it(0, Dialog, ""), says(1, asks), it(1, Button, "Cancel"), it(1, Button, "Delete"), it(1, Document, "Why")}
		for _, f := range files {
			items = append(items, it(1, Row, ""), says(len(items), f))
		}
		return New(items)
	}
	was := box("Delete a.pdf?")[4]
	for i, what := range map[int]string{4: "Delete", 5: "field"} {
		if _, ok := box("Delete b.pdf?").Again(box("Delete a.pdf?")[i]); ok {
			t.Errorf("the %s of another box was taken for it", what)
		}
	}
	for i, what := range map[int]string{3: "the button beside it", 4: "the one after that"} {
		if _, ok := box("Deleting Alice Smith in 9 seconds").Again(box("Deleting Alice Smith in 10 seconds")[i]); !ok {
			t.Errorf("%s is lost while the box counts down", what)
		}
	}
	typed := box("Delete a.pdf?")
	typed[5].Value = "It is old"
	if _, ok := New(append(typed, says(5, "It is old"))).Again(was); !ok { // a program may tell it as a text in the field too
		t.Error("it is lost once something is typed in the box")
	}
	group := func(name string) View {
		return New([]Item{it(-1, Window, "Boards"), {Kind: Group, Name: name, W: 9, H: 9}, it(1, Button, "Clear")})
	}
	if _, ok := group("Done").Again(group("To do")[2]); ok {
		t.Error("the Clear of another group was taken for it")
	}
}

// grows fails when more of something takes over so many times as long as a
// little of it. How long it takes says nothing on a machine that is busy with
// other things too.
func grows(t *testing.T, little, much, most int, work func(n int)) {
	t.Helper()
	took := func(n int) time.Duration {
		best := time.Hour
		for range 3 {
			began := time.Now()
			work(n)
			best = min(best, time.Since(began))
		}
		return best
	}
	if one, all := took(little), took(much); all > time.Duration(most)*one {
		t.Errorf("%d take %s, and %d take %s", little, one, much, all)
	}
}

// A page may make one row of all it has, or none. Either is read in time.
func TestAPageOfManyAlikeIsReadInTime(t *testing.T) { //nolint:paralleltest // it is timed
	for what, c := range map[string]struct {
		in   Kind
		each []Item
	}{
		"in one row":            {Row, []Item{it(2, Button, "Like")}},
		"in no row":             {Group, []Item{it(2, Button, "Like")}},
		"with a field for each": {Group, []Item{it(2, Field, "Note"), it(2, Button, "Like")}},
	} {
		t.Run(what, func(t *testing.T) { //nolint:paralleltest // it is timed
			grows(t, 1000, 8000, 30, func(n int) { // far more, were each compared with every other
				items := []Item{it(-1, Window, "Wide"), it(0, Page, ""), it(1, c.in, "")}
				for len(items) < n {
					items = append(items, c.each...)
				}
				New(items).List()
			})
		})
	}
}

// A field may hold a book, and everything around it is known by that too.
func TestABookIsReadOnceHoweverMuchStandsAroundIt(t *testing.T) { //nolint:paralleltest // it is timed
	book := strings.Repeat("It was a dark and stormy night. ", 10_000)
	grows(t, 1, 60, 8, func(n int) {
		items := []Item{it(-1, Window, "Notes"), with(it(0, Document, "Note"), func(d *Item) { d.Lines = book })}
		for i := range n {
			items = append(items, it(0, Button, fmt.Sprint("Button ", i)))
		}
		New(items)
	})
}

// Everything in a row of a whole page is known by all of it.
func TestAnItemOfAVeryLongRowIsKnownByAllOfIt(t *testing.T) {
	t.Parallel()

	const many = 500
	items := []Item{it(-1, Window, "Wide"), it(0, Page, ""), it(1, Row, "")}
	for range many {
		items = append(items, it(2, Button, "Like"))
	}
	v := New(slices.Clone(items))
	if got, ok := v.Again(v[100]); !ok || got.known.nth != 98 || got.known.among != many {
		t.Errorf("found %d of %d (%v)", got.known.nth, got.known.among, ok)
	}
	for what, i := range map[string]int{"another item of it": 5, "the item itself": 100} {
		now := slices.Clone(items)
		now[i].Value = "liked"
		if _, ok := New(now).Again(v[100]); ok {
			t.Errorf("it is found though %s changed", what)
		}
	}
}

func TestAViewDiffersWhenWhatItShowsDoes(t *testing.T) {
	t.Parallel()

	base := func() []Item {
		return []Item{it(-1, Window, "Mail"), with(it(0, Document, "To"), func(i *Item) { i.Value, i.Lines = "a b", "a b" }), it(0, Checkbox, "Urgent")}
	}
	was := View(base()).Mark()
	if View(base()).Mark() != was {
		t.Fatal("the same view twice has two marks")
	}
	for what, change := range map[string]func(*Item){
		"a name":                 func(i *Item) { i.Name = "Cc" },
		"what it holds":          func(i *Item) { i.Value = "a" },
		"a line break in it":     func(i *Item) { i.Lines = "a\nb" },
		"what it says of itself": func(i *Item) { i.Hint = "Write here" },
		"its place":              func(i *Item) { i.Y = 40 },
		"whether it can be used": func(i *Item) { i.Enabled = false },
		"whether it is on":       func(i *Item) { i.State = On },
	} {
		now := base()
		change(&now[1])
		if View(now).Mark() == was {
			t.Errorf("%s changed and the mark did not", what)
		}
	}
	now := base()
	now[1].Focused = true
	if View(now).Mark() != was {
		t.Error("the cursor alone made a difference")
	}
}

// Hands read other programs, which may say anything: an item inside itself, or
// inside one that is not there.
func TestAViewThatMakesNoSenseIsReadAllTheSame(t *testing.T) {
	t.Parallel()

	v := New([]Item{it(0, Window, "Odd"), it(2, Row, ""), it(1, Text, "a"), it(99, Button, "Lost"), it(4, Link, "Itself"), it(-7, Page, "")})
	if got := v.List(); !strings.Contains(got.Text, "Lost") || !strings.Contains(got.Text, "Itself") {
		t.Errorf("got %q", got.Text)
	}
	if v.Inside(4, 0) {
		t.Error("an item inside itself is in the window")
	}
	_ = Menus(v).String()
	if got := View(nil).List(); got.Text != "" || got.Len() != 0 || View(nil).Title() != "" || !View(nil).Nameless() {
		t.Errorf("an empty view has %q", got.Text)
	}
}

func TestAWindowWithoutNamesNeedsAPicture(t *testing.T) {
	t.Parallel()

	browser := []Item{
		it(-1, Window, "Map"), it(0, Button, "Reload"), it(0, Button, "Back"), it(0, Link, "Bookmarks"), it(0, Button, "Tabs"),
		it(0, Button, "Menu"), it(0, Button, "Share"), it(0, Page, ""), it(7, Image, ""),
	}
	if !New(browser).Nameless() {
		t.Error("a drawing in a browser counts as full of names")
	}
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		browser = append(browser, it(7, Link, n))
	}
	if New(browser).Nameless() {
		t.Error("a page with links counts as nameless")
	}
}

// A chat says whose it is at its head. Who else has written there, or stands in
// a list or on a button, does not count.
func TestAWindowIsHeadedByAName(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		at   []Item
		want bool
	}{
		{"Dana Kim", []Item{says(0, "Dana Kim")}, true},
		{"Dana Kim", []Item{it(0, Heading, "Dana Kim, online")}, true},
		{"Dana", []Item{says(0, "Dana Kim")}, false},
		{"Dana", []Item{says(0, "Danai")}, false},
		{"Dana Kim", []Item{says(0, "From Dana Kim")}, false},
		{"Dana Kim", []Item{it(0, Row, ""), says(1, "Dana Kim")}, false},
		{"Dana Kim", []Item{it(0, Button, "Dana Kim")}, false},
		{"", []Item{says(0, "Dana Kim")}, false},
	} {
		if got := New(append([]Item{it(-1, Window, "Chat")}, c.at...)).Headed(c.name); got != c.want {
			t.Errorf("headed by %q with %+v: %v, want %v", c.name, c.at, got, c.want)
		}
	}
}

// Of several buttons with one name a person has to know which is meant, by what
// stands around it: names, and not a word that every entry has or a clock.
func TestAnItemIsToldByWhatStandsAroundIt(t *testing.T) {
	t.Parallel()

	del := it(0, Button, "Delete")
	for what, c := range map[string]struct {
		at            []Item
		item          int
		before, after string
	}{
		"a name before it":        {[]Item{says(0, "Alice"), says(0, "Admin"), del, says(0, "Bob"), says(0, "Admin"), del}, 3, "Alice", "Bob"},
		"the last one":            {[]Item{says(0, "Alice"), says(0, "Admin"), del, says(0, "Bob"), says(0, "Admin"), del}, 6, "Bob", ""},
		"a name after it":         {[]Item{del, says(0, "Alice"), says(0, "Admin"), del, says(0, "Bob"), says(0, "Admin")}, 1, "", "Alice"},
		"the only one":            {[]Item{says(0, "This cannot be undone."), del, it(0, Button, "Cancel")}, 2, "This cannot be undone.", ""},
		"a link and its text":     {[]Item{it(0, Link, "Alice"), says(1, "Alice"), says(0, "Admin"), del, it(0, Link, "Bob"), says(5, "Bob"), says(0, "Admin"), del}, 4, "Alice", "Bob"},
		"what a field holds":      {[]Item{with(it(0, Field, "Email"), func(f *Item) { f.Value = "a@x.io" }), del}, 2, "a@x.io", ""},
		"a password is not told":  {[]Item{with(it(0, Password, "Password"), func(f *Item) { f.Value = "secret" }), del}, 2, "", ""},
		"what changes by itself":  {[]Item{says(0, "Alice"), says(0, "10:41"), says(0, "Resend in 30s"), del}, 4, "Alice", ""},
		"what a box asks":         {[]Item{says(0, "Alice"), it(0, Dialog, ""), says(2, "Delete a.pdf?"), it(2, Button, "Cancel"), it(2, Button, "Delete"), says(0, "Bob")}, 5, "Delete a.pdf?", ""},
		"what is far from it":     {append(slices.Repeat([]Item{says(0, "Admin")}, 1), append([]Item{says(0, "Alice")}, append(slices.Repeat([]Item{says(0, "x")}, 8), del)...)...), 11, "x", ""},
		"nothing says anything":   {[]Item{it(0, Button, "Edit"), del}, 2, "", ""},
		"its own text is no news": {[]Item{del, says(1, "for ever")}, 1, "", ""},
	} {
		v := New(append([]Item{it(-1, Window, "Team")}, c.at...))
		if before, after := v.Around(c.item); before != c.before || after != c.after {
			t.Errorf("%s: %q and %q, want %q and %q", what, before, after, c.before, c.after)
		}
	}
}

// A page can write a name so that it reads as Delete and compares as something
// else. What shows nothing is taken out of names, and left in what a field holds:
// that is compared with the field itself.
func TestANameHasNoSignsThatShowNothing(t *testing.T) {
	t.Parallel()

	v := New([]Item{it(-1, Window, "Mail"), it(0, Button, "Del\u200bete"), with(it(0, Field, "\u2066Name\u2069"), func(i *Item) { i.Value = "a\u200eb" })})
	if v[1].Label() != "Delete" || v[2].Label() != "Name" || v[2].Value != "a\u200eb" {
		t.Errorf("read %q and %q holding %q", v[1].Label(), v[2].Label(), v[2].Value)
	}
}

// Some names in a window tell what kind it is: what can be used and what heads it,
// each once, those of a web page before what stands around it.
func TestAWindowHasNames(t *testing.T) {
	t.Parallel()
	shop := New([]Item{
		it(-1, Window, "Safari"), it(0, Button, "New tab"), it(0, Button, "Share"), it(0, Page, "Shoes"),
		it(3, Heading, "Trail shoes"), says(3, "Free returns"), it(3, Button, "Size 9"), it(3, Button, "Size 9"), it(3, Button, "Buy\nnow"), it(3, Button, ""),
	})
	for most, want := range map[int]string{0: "", 2: "Trail shoes|Size 9", 4: "Trail shoes|Size 9|Buy now|New tab", 9: "Trail shoes|Size 9|Buy now|New tab|Share"} {
		if got := strings.Join(shop.Names(most), "|"); got != want {
			t.Errorf("%d names: %q, want %q", most, got, want)
		}
	}
	if got := New([]Item{it(-1, Window, "Mail"), it(0, Button, "Reply"), it(0, Row, "Dana")}).Names(8); strings.Join(got, "|") != "Reply|Dana" {
		t.Errorf("with no page: %q", got)
	}
}

// What a window shows is found by its words, those of a page first.
func TestAWindowHasTexts(t *testing.T) {
	t.Parallel()
	v := New([]Item{it(-1, Window, "Shop"), it(0, Text, "Bookmarks"), it(0, Button, "Reload"), it(0, Page, "Prices"), it(3, Text, "Basic plan"), it(3, Button, "Buy"), it(3, Text, "9 a month"), it(3, Text, "Basic plan")})
	for most, want := range map[int]string{9: "Basic plan|9 a month|Bookmarks", 2: "Basic plan|9 a month", 0: ""} {
		if got := strings.Join(v.Texts(most), "|"); got != want {
			t.Errorf("the first %d are %q, want %q", most, got, want)
		}
	}
	if got := New([]Item{it(-1, Window, "Builder"), it(0, Text, "The disk is full")}).Texts(9); strings.Join(got, "|") != "The disk is full" {
		t.Errorf("with no page it has %q", got)
	}
}
