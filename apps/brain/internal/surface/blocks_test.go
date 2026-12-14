package surface

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestBlocksFlattenTheTreeInOrder(t *testing.T) {
	s := mustParse(t, `{"components":[
	  {"id":"root","component":"Column","children":["card","row","list","d","t","f"]},
	  {"id":"card","component":"Card","child":"h"},
	  {"id":"h","component":"Text","text":"Spend\nthis week"},
	  {"id":"row","component":"Row","children":["a","b"]},
	  {"id":"a","component":"Text","text":"left"},
	  {"id":"b","component":"Text","text":"right"},
	  {"id":"list","component":"List","children":["i1","i2"]},
	  {"id":"i1","component":"Text","text":"one"},
	  {"id":"i2","component":"Text","text":"two"},
	  {"id":"d","component":"Divider"},
	  {"id":"t","component":"Table","columns":["A","B"],"rows":[["x\ny",1]]},
	  {"id":"f","component":"TextField","label":"Your email"}
	]}`)
	got := s.Blocks()
	want := []Block{
		{Kind: BlockText, Text: "Spend\nthis week"},
		{Kind: BlockText, Text: "left   right"},
		{Kind: BlockList, Text: "- one\n- two", Items: []string{"one", "two"}},
		{Kind: BlockDivider, Text: "———"},
		{Kind: BlockTable, Text: "A | B\nx y | 1", Columns: []string{"A", "B"}, Rows: [][]string{{"x y", "1"}}},
		{Kind: BlockText, Text: "Tell me: Your email"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Blocks =\n%#v\nwant\n%#v", got, want)
	}
}

func TestAChoiceBlockCarriesItsOptionsAndItsWords(t *testing.T) {
	s := mustParse(t, sample)
	blocks := s.Blocks()
	last := blocks[len(blocks)-1]
	if last.Kind != BlockChoice || last.Choice == nil {
		t.Fatalf("last block = %#v, want the choice", last)
	}
	want := Choice{Label: "Pause Digest?", Options: []Option{{"Yes", "y"}, {"No", "n"}}}
	if !reflect.DeepEqual(*last.Choice, want) {
		t.Errorf("Choice = %#v, want %#v", *last.Choice, want)
	}
	if !strings.HasSuffix(last.Text, "Reply with a number.") {
		t.Errorf("a choice's words are what Plain says: %q", last.Text)
	}
	c, ok := s.Choice()
	if !ok || !reflect.DeepEqual(c, want) {
		t.Errorf("Choice() = %#v, %v", c, ok)
	}
	if _, ok := mustParse(t, `{"components":[{"id":"root","component":"Text","text":"x"}]}`).Choice(); ok {
		t.Error("a surface with no ChoicePicker has no choice")
	}
}

func TestPickNamesOnlyTheOptionsAndAsManyAsMayBeChosen(t *testing.T) {
	one := Choice{Options: []Option{{"Yes", "y"}, {"No", "n"}, {"Later", "l"}}}
	many := one
	many.Multi = true
	cases := []struct {
		name string
		c    Choice
		at   []int
		want []Option
		ok   bool
	}{
		{"one of one", one, []int{1}, []Option{{"No", "n"}}, true},
		{"several, in the options' order", many, []int{2, 0}, []Option{{"Yes", "y"}, {"Later", "l"}}, true},
		{"several where one may be", one, []int{0, 1}, nil, false},
		{"past the last", one, []int{3}, nil, false},
		{"before the first", one, []int{-1}, nil, false},
		{"one named twice", many, []int{0, 0}, nil, false},
		{"nothing", many, nil, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := c.c.Pick(c.at)
			if ok != c.ok || !reflect.DeepEqual(got, c.want) {
				t.Errorf("Pick(%v) = %v, %v; want %v, %v", c.at, got, ok, c.want, c.ok)
			}
		})
	}
}

func TestFromMessageReadsBackWhatMessageWrote(t *testing.T) {
	s := mustParse(t, sample)
	raw, err := s.Message("call-1")
	if err != nil {
		t.Fatal(err)
	}
	back, id, err := FromMessage(raw)
	if err != nil {
		t.Fatal(err)
	}
	if id != "call-1" || back.Plain() != s.Plain() || !reflect.DeepEqual(back.Blocks(), s.Blocks()) {
		t.Errorf("read back as %q: %q", id, back.Plain())
	}
}

// A stored message is checked again: one changed since, or written against
// another catalogue, is refused rather than drawn.
func TestFromMessageRefusesWhatParseWould(t *testing.T) {
	raw, err := mustParse(t, sample).Message("call-1")
	if err != nil {
		t.Fatal(err)
	}
	good := string(raw)
	cases := []struct{ name, in, want string }{
		{"another version", strings.Replace(good, `"version":"1.0"`, `"version":"0.9"`, 1), "version"},
		{"another catalogue", strings.Replace(good, CatalogID, "urn:other", 1), "catalog"},
		{"no surface id", strings.Replace(good, `"surfaceId":"call-1"`, `"surfaceId":""`, 1), "surface id"},
		{"a component not in the catalogue", strings.Replace(good, `"component":"Table"`, `"component":"Image"`, 1), "not a component"},
		{"more after the message", good + `{}`, "more after"},
		{"an unknown field", strings.Replace(good, `"createSurface":{`, `"createSurface":{"script":"x",`, 1), "script"},
		{"another message", `{"version":"1.0","deleteSurface":{"surfaceId":"call-1"}}`, "deleteSurface"},
		{"two questions", strings.Replace(good, `{"id":"h","component":"Text","text":{"@path":"/title"}}`,
			`{"id":"h","component":"TextField","label":"x"}`, 1), "asks one thing"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := FromMessage([]byte(c.in))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("FromMessage = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

// A reply's detail reads back into its surface and whose it is; one with no
// surface, or one that is not the detail show writes, does not.
func TestFromDetailReadsWhatShowWrote(t *testing.T) {
	msg, err := mustParse(t, sample).Message("call-1")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(Detail{Surface: msg, By: "researcher"})
	s, d, err := FromDetail(raw)
	if err != nil || d.By != "researcher" || s.Plain() != mustParse(t, sample).Plain() {
		t.Fatalf("FromDetail = %q, %+v, %v", s.Plain(), d, err)
	}
	raw, _ = json.Marshal(Detail{Surface: msg, By: "research\n  bot"})
	if _, d, err := FromDetail(raw); err != nil || d.By != "research bot" {
		t.Errorf("a name over two lines reads %q, %v; want it on one", d.By, err)
	}
	for name, in := range map[string]string{
		"no surface": `{"by":"x"}`, "a caption": `{"caption":"x"}`, "not JSON": `{`, "null": `null`,
	} {
		if _, _, err := FromDetail([]byte(in)); err == nil {
			t.Errorf("%s: read as a surface", name)
		}
	}
}

// What SaidBy writes, SplitSaid reads back: the name on one line and the
// words, the name taken off once. The run answering's words are as they are.
func TestADelegatesWordsRoundTrip(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct{ by, words, name string }{
		"a delegate":            {"researcher", "found it", "researcher"},
		"words naming it again": {"researcher", "researcher: found it", "researcher"},
		"a newline in its name": {"re\nsearcher", "found it", "re searcher"},
		"the run answering":     {"", "found it", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			gotName, gotWords := SplitSaid(tc.by, SaidBy(tc.by, tc.words))
			if gotName != tc.name || gotWords != tc.words {
				t.Errorf("SplitSaid = %q, %q; want %q, %q", gotName, gotWords, tc.name, tc.words)
			}
		})
	}
}

// A surface's first Chart, in the order it is drawn, is the one a chat is
// sent a picture of, as checked: its words one line each, its numbers read
// from the data model too.
func TestFirstChartIsTheFirstDrawn(t *testing.T) {
	s := mustParse(t, `{"components":[{"id":"root","component":"Column","children":["intro","card","second"]},`+
		`{"id":"intro","component":"Text","text":"Spend"},{"id":"card","component":"Card","child":"first"},`+
		`{"id":"first","component":"Chart","kind":"line","title":{"@path":"/t"},"unit":"US dollars","categories":{"@path":"/c"},`+
		`"series":[{"name":"Runs","values":{"@path":"/v"}}]},`+
		`{"id":"second","component":"Chart","kind":"bar","title":"Other","categories":["x"],"series":[{"name":"s","values":[1]}]}],`+
		`"dataModel":{"t":"Week\nby day","c":["Mon","Tue"],"v":[1,2.5]}}`)
	got, ok := s.FirstChart()
	want := Chart{
		Kind: "line", Title: "Week by day", Unit: "US dollars", Categories: []string{"Mon", "Tue"},
		Series: []Series{{Name: "Runs", Values: []float64{1, 2.5}}},
	}
	if !ok || !reflect.DeepEqual(got, want) || !got.Line() {
		t.Errorf("FirstChart = %+v, %v; want %+v", got, ok, want)
	}
	if _, ok := mustParse(t, sample).FirstChart(); ok {
		t.Error("a surface with no Chart has one")
	}
}

// A chart whose lists no longer resolve, or whose series has not a value for
// each category, has no picture and says its title alone, rather than
// drawing or reading past its end. Parse refuses both; this is the data
// model changed under a checked surface.
func TestAChartThatDoesNotResolveIsNotDrawn(t *testing.T) {
	for name, data := range map[string]map[string]any{
		"a value short":         {"c": []any{"Mon", "Tue"}, "v": []any{1.0}},
		"values not numbers":    {"c": []any{"Mon", "Tue"}, "v": []any{"1", "2"}},
		"categories not a list": {"c": "Mon", "v": []any{1.0, 2.0}},
		"categories gone":       {"v": []any{1.0, 2.0}},
	} {
		t.Run(name, func(t *testing.T) {
			s := mustParse(t, `{"components":[{"id":"root","component":"Chart","kind":"bar","title":"Spend",`+
				`"categories":{"@path":"/c"},"series":[{"name":"Runs","values":{"@path":"/v"}}]}],`+
				`"dataModel":{"c":["Mon","Tue"],"v":[1,2]}}`)
			s.data = data
			if got, ok := s.FirstChart(); ok {
				t.Errorf("FirstChart = %+v, want none", got)
			}
			if got := s.Plain(); got != "Spend" {
				t.Errorf("Plain = %q, want the title alone", got)
			}
		})
	}
}
