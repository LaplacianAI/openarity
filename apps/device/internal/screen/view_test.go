package screen

import (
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

func labels(all []Item) string {
	var out []string
	for _, t := range all {
		out = append(out, t.Label())
	}
	return strings.Join(out, "|")
}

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
		{"...", false, ""},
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
	if got := New([]Item{it(-1, Window, "ファイル"), it(0, Button, "削除しない")}).Named("削除", false); len(got) != 0 {
		t.Errorf("“delete” is %q, which says not to", labels(got))
	}
	accents := New([]Item{it(-1, Window, "Files"), it(0, Row, "Re\u0301sume\u0301.pdf")})
	if got := accents.Named("résumé.pdf", false); len(got) != 1 {
		t.Error("a name with accents was not found in its other way of writing")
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
	if _, ok := rows([]string{"Untitled"}).Again(deletes(twins)[1]); ok {
		t.Error("one of two alike went, and the other was taken for it")
	}

	// What is typed in a field of the row makes no other row of it.
	note := func(v View) *Item { return &v[5] }
	typed := rows(acme10, acme20)
	note(typed).Value = "paid"
	typed = New(typed)
	if got, ok := typed.Again(*note(was)); !ok || got.Kind != Field || got.Value != "paid" {
		t.Errorf("a field in a row, once typed in, is %+v (%v)", got, ok)
	}
	greyed := rows(acme10)
	greyed[4].Enabled = false
	if _, ok := greyed.Again(deletes(rows(acme10))[0]); ok {
		t.Error("one that is greyed out was found as if it could be used")
	}
	made := it(0, Button, "Delete") // by no view, so nobody knows which it is
	if _, ok := (View{it(-1, Window, "Files"), made}).Again(made); ok {
		t.Error("an item of no view was found in one")
	}
}

// A page may make one row of all it has. Everything in it is then known by all
// of it, which must not take long.
func TestARowOfAWholePageIsReadInTime(t *testing.T) {
	t.Parallel()

	items := []Item{it(-1, Window, "Wide"), it(0, Page, ""), it(1, Row, "")}
	const many = 30000
	for range many {
		items = append(items, it(2, Button, "Like"))
	}
	began := time.Now()
	v := New(items)
	if took := time.Since(began); took > 5*time.Second { // a hundredth of one, unless each is compared with every other
		t.Errorf("it took %s", took)
	}
	if got, ok := v.Again(v[100]); !ok || got.id.nth != 98 || got.id.among != many {
		t.Errorf("found %d of %d (%v)", got.id.nth, got.id.among, ok)
	}
	for what, i := range map[string]int{"another item of it": 5, "the item itself": 100} {
		now := append([]Item(nil), v...)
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
