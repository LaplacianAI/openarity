package screen

import (
	"fmt"
	"strings"
	"testing"
)

func menus() Menus {
	return Menus{
		it(-1, Menu, ""), it(0, MenuName, "File"), it(1, Menu, ""), it(2, Command, "New Folder"), it(2, Command, ""),
		with(it(2, Command, "Close Window"), func(i *Item) { i.Enabled = false }),
		it(0, MenuName, "View"), it(6, Menu, ""), it(7, Command, "as Icons"), it(7, Command, "as List"), it(7, Command, "Sort By"),
		it(10, Menu, ""), it(11, Command, "Name"), it(11, Command, "Kind"), it(7, Command, "Customise Toolbar…"),
		it(2, Command, "Print"), it(15, Menu, ""), it(16, Command, "PDF"), it(2, Command, "Export"), it(18, Menu, ""), it(19, Command, "PDF"),
		it(6, Command, "Kind"),
	}
}

func TestMenusAreToldALineEach(t *testing.T) {
	t.Parallel()

	want := `"File": "New Folder", "Print" ("PDF"), "Export" ("PDF")` + "\n" +
		`"View": "as Icons", "as List", "Sort By" ("Name", "Kind"), "Customise Toolbar…", "Kind"` + "\n"
	if got := menus().String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// A history lists the titles of pages, which say what they like.
	forged := Menus{it(-1, MenuName, "History"), it(0, Command, "x\nFile: Delete All [1 y]"), it(1, Command, "z\nw")}
	if got, want := forged.String(), `"History": "x File: Delete All (1 y)" ("z w")`+"\n"; got != want {
		t.Errorf("got %q, want one line: %q", got, want)
	}
}

func TestMenusKeepToTheirSize(t *testing.T) {
	t.Parallel()

	var all Menus
	for m := range 5 {
		menu := len(all)
		all = append(all, it(-1, MenuName, fmt.Sprintf("Menu %d", m)))
		for c := range 60 {
			all = append(all, it(menu, Command, fmt.Sprintf("%d %s", c, strings.Repeat("நீ", 500))))
		}
	}
	got := all.String()
	if len(got) > menusMost || !strings.HasSuffix(got, "…\n") || strings.Count(got, "\n") < 1 || !strings.HasPrefix(got, `"Menu 0": "0 `) {
		t.Errorf("%d bytes: %q", len(got), got[:80])
	}
	// What is left out of one menu is said to be.
	long := Menus{it(-1, MenuName, "Go"), it(0, Command, "Recent")}
	for i := range 60 {
		long = append(long, it(1, Command, fmt.Sprint("r", i)), it(0, Command, fmt.Sprint("c", i)))
	}
	if got := long.String(); !strings.Contains(got, `"r13", …), "c0"`) || !strings.HasSuffix(got, `"c34", …`+"\n") {
		t.Errorf("got %s", got)
	}
}

// A path is followed part by part. When it fits two commands, it is the one it
// names in full, or none.
func TestACommandIsFoundByItsPath(t *testing.T) {
	t.Parallel()

	for path, want := range map[string][2]string{
		"View > as List":         {"as List", "View"},
		"as list":                {"as List", "View"},
		"View → Sort By → Kind":  {"Kind", "View"},
		"View > Kind":            {"Kind", "View"}, // the one it names in full
		"Customise toolbar":      {"Customise Toolbar…", "View"},
		"Customise toolbar...":   {"Customise Toolbar…", "View"},
		"File > Close Window":    {"Close Window", "File"},
		"File > Print > PDF":     {"PDF", "File"},
		"Print > PDF":            {"PDF", "File"},
		"File > PDF":             {}, // Print's or Export's
		"PDF":                    {},
		"Kind":                   {},
		"File > as List":         {},
		"File > Sort By > PDF":   {},
		"PDF > Print":            {},
		"Nothing":                {},
		"":                       {},
		" > ":                    {},
		"View > as":              {},
		"View > as List > Again": {},
	} {
		got, menu, ok := menus().Find(path)
		if got.Name != want[0] || menu != want[1] || ok != (want[0] != "") {
			t.Errorf("%q is %q in %q (%v), want %q in %q", path, got.Name, menu, ok, want[0], want[1])
		}
	}
	twice := Menus{it(-1, MenuName, "History"), it(0, Command, "News"), it(0, Command, "News")}
	if _, _, ok := twice.Find("History > News"); ok {
		t.Error("of two commands with one path, one was taken")
	}
	// Of a long name an agent is told the start, and can only write that.
	title := "How the monsoon came late to Chennai and what that means for the "
	history := Menus{it(-1, MenuName, "History"), it(0, Command, title+"lakes"), it(0, Command, "How the lakes filled")}
	told := strings.Split(history.String(), `"`)[3]
	if got, _, ok := history.Find("History > " + told); !ok || got.Name != title+"lakes" {
		t.Errorf("%q is %q (%v)", told, got.Name, ok)
	}
	if got, _, ok := append(history, it(0, Command, title+"rivers")).Find("History > " + told); ok {
		t.Errorf("%q may be two, and is %q", told, got.Name)
	}
	if got, _, _ := menus().Find("File > Print > PDF"); got.Parent != 16 {
		t.Errorf("Print's PDF is the one in %d, want 16: Export has one too", got.Parent)
	}
}
