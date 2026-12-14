package surface

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const sample = `{
  "components": [
    {"id":"root","component":"Column","children":["h","t","pick"]},
    {"id":"h","component":"Text","text":{"@path":"/title"}},
    {"id":"t","component":"Table","columns":["Agent","Spent"],"rows":[["Triage",12],["Digest","41k"]]},
    {"id":"pick","component":"ChoicePicker","label":"Pause Digest?","options":[{"label":"Yes","value":"y"},{"label":"No","value":"n"}]}
  ],
  "dataModel": {"title": "Spend this week"}
}`

func mustParse(t *testing.T, in string) Surface {
	t.Helper()
	s, err := Parse([]byte(in), nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestASurfaceIsSaidInPlainText(t *testing.T) {
	s := mustParse(t, sample)
	want := "Spend this week\nAgent | Spent\nTriage | 12\nDigest | 41k\nPause Digest?\n1. Yes\n2. No\nReply with a number."
	if got := s.Plain(); got != want {
		t.Errorf("Plain =\n%s\nwant\n%s", got, want)
	}
	if !s.Asks() {
		t.Error("a surface with a ChoicePicker asks")
	}
}

func TestTheMessageIsA2UIAndTheComponentsComeBackAsChecked(t *testing.T) {
	raw, err := mustParse(t, sample).Message("call-1")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Version       string `json:"version"`
		CreateSurface struct {
			SurfaceID  string           `json:"surfaceId"`
			CatalogID  string           `json:"catalogId"`
			Components []map[string]any `json:"components"`
			DataModel  map[string]any   `json:"dataModel"`
		} `json:"createSurface"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != "1.0" || m.CreateSurface.SurfaceID != "call-1" || m.CreateSurface.CatalogID != CatalogID {
		t.Errorf("message = %s", raw)
	}
	if n := len(m.CreateSurface.Components); n != 4 || m.CreateSurface.Components[0]["id"] != "root" {
		t.Errorf("components = %v", m.CreateSurface.Components)
	}
	if got := m.CreateSurface.Components[1]["text"]; fmt.Sprint(got) != "map[@path:/title]" {
		t.Errorf("a bound string must stay a binding, got %v", got)
	}
	if m.CreateSurface.DataModel["title"] != "Spend this week" {
		t.Errorf("dataModel = %v", m.CreateSurface.DataModel)
	}
}

// What clean takes out is out of what is stored too, data model included,
// not only out of the text a channel is sent.
// dropHidden stands in for the runtime's cleaning: it drops the two hidden
// characters these tests use.
func dropHidden(s string) string {
	return strings.NewReplacer("\u202e", "", "\u2066", "").Replace(s)
}

func TestCleanIsAppliedToWhatIsStored(t *testing.T) {
	drop := dropHidden
	in := `{"components":[{"id":"root","component":"Column","children":["a","b","c"]},` +
		`{"id":"a","component":"Text","text":"x\u202ey"},` +
		`{"id":"b","component":"Table","columns":["h\u202e"],"rows":[["c\u202e"]]},` +
		`{"id":"c","component":"ChoicePicker","label":{"@path":"/q\u202e"},"value":{"@path":"/q\u202e"},"options":[{"label":"o\u202e","value":"v\u202e"},{"label":"p","value":"w"}]}],` +
		`"dataModel":{"q\u202e":"q\u202e","deep":["d\u202e"]}}`
	s, err := Parse([]byte(in), drop)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.Message("c")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "\u202e") || strings.Contains(string(raw), `\u202e`) || strings.Contains(s.Plain(), "\u202e") {
		t.Errorf("message %s keeps what clean drops", raw)
	}
}

func TestEveryRuleRefusesWhatItGuards(t *testing.T) {
	root := func(rest string) string {
		return `{"components":[{"id":"root","component":"Column","children":["a"]},` + rest + `]}`
	}
	one := func(c string) string { return `{"components":[` + c + `]}` }
	deep := `{"components":[{"id":"root","component":"Card","child":"a"},{"id":"a","component":"Card","child":"b"},` +
		`{"id":"b","component":"Card","child":"c"},{"id":"c","component":"Card","child":"d"},` +
		`{"id":"d","component":"Card","child":"e"},{"id":"e","component":"Card","child":"f"},` +
		`{"id":"f","component":"Text","text":"x"}]}`
	two := `[{"label":"a","value":"a"},{"label":"b","value":"b"}]`
	cases := []struct{ name, in, want string }{
		{"no components", `{"components":[]}`, "no components"},
		{"unknown top field", `{"components":[{"id":"root","component":"Text","text":"x"}],"html":"<b>"}`, "html"},
		{"a stray brace after the object", `{"components":[{"id":"root","component":"Text","text":"x"}]}}`, "more after it"},
		{"a value that is a number", one(`{"id":"root","component":"TextField","label":"x","value":5}`), "a value is text"},
		{"a field label of nothing but spaces", one(`{"id":"root","component":"TextField","label":"  "}`), "label is empty"},
		{"an id holding a hidden character", one(`{"id":"ro\u202eot","component":"Text","text":"x"}`), "an id is plain text"},
		{"a child naming an id with a hidden character", `{"components":[{"id":"root","component":"Card","child":"a\u2066"},{"id":"a\u2066","component":"Text","text":"x"}]}`, "an id is plain text"},
		{"two keys that clean to one", `{"components":[{"id":"root","component":"Text","text":{"@path":"/a"}}],"dataModel":{"a":"x","a\u202e":"y"}}`, "reads as another key"},
		{"a key that cleans to nothing", `{"components":[{"id":"root","component":"Text","text":"x"}],"dataModel":{"\u202e":"y"}}`, "reads as another key, or as nothing"},
		{"a list value holding a null", one(`{"id":"root","component":"ChoicePicker","value":[null],"options":[{"label":"a","value":"a"},{"label":"b","value":"b"}]}`), "a value is text"},
		{"a value binding that finds nothing", one(`{"id":"root","component":"TextField","label":"x","value":{"@path":"/nope"}}`), "finds no text"},
		{"more after the object", `{"components":[{"id":"root","component":"Text","text":"x"}]} {"x":1}`, "more after it"},
		{"unknown component", one(`{"id":"root","component":"Image","text":"x"}`), "not a component here"},
		{"an image's address has no field to hide in", one(`{"id":"root","component":"Text","text":"x","url":"http://e"}`), "url"},
		{"a field of another type", one(`{"id":"root","component":"Text","text":"x","columns":["a"]}`), "does not take columns"},
		{"no root", one(`{"id":"a","component":"Text","text":"x"}`), `"root"`},
		{"dangling child", root(`{"id":"b","component":"Text","text":"x"}`), `"a" is named as a child`},
		{"orphan", `{"components":[{"id":"root","component":"Text","text":"x"},{"id":"z","component":"Text","text":"y"}]}`, "not under root"},
		{"one child under two parents", `{"components":[{"id":"root","component":"Column","children":["p","q"]},{"id":"p","component":"Card","child":"a"},{"id":"q","component":"Card","child":"a"},{"id":"a","component":"Text","text":"x"}]}`, "two parents"},
		{"a child twice", `{"components":[{"id":"root","component":"Column","children":["a","a"]},{"id":"a","component":"Text","text":"x"}]}`, "two parents"},
		{"a cycle", one(`{"id":"root","component":"Card","child":"root"}`), "two parents"},
		{"duplicate id", `{"components":[{"id":"root","component":"Text","text":"x"},{"id":"root","component":"Text","text":"y"}]}`, "unique"},
		{"an id too long", root(`{"id":"` + strings.Repeat("a", 65) + `","component":"Text","text":"x"}`), "1 to 64"},
		{"an id with a control character", one(`{"id":"ro\u0007ot","component":"Text","text":"x"}`), "plain text"},
		{"seven levels", strings.Replace(deep, `{"id":"f","component":"Text","text":"x"}`, `{"id":"f","component":"Card","child":"g"},{"id":"g","component":"Text","text":"x"}`, 1), "nests deeper"},
		{"31 children", many(31), "1 to 30 children"},
		{"61 components", manyColumns(61), "60 at most"},
		{"9 columns", one(`{"id":"root","component":"Table","columns":[` + strings.TrimSuffix(strings.Repeat(`"c",`, 9), ",") + `],"rows":[[` + strings.TrimSuffix(strings.Repeat(`"x",`, 9), ",") + `]]}`), "1 to 8 columns"},
		{"51 rows", one(`{"id":"root","component":"Table","columns":["c"],"rows":[` + strings.TrimSuffix(strings.Repeat(`["x"],`, 51), ",") + `]}`), "1 to 50 rows"},
		{"table row of the wrong width", one(`{"id":"root","component":"Table","columns":["a","b"],"rows":[["x"]]}`), "wrong number of cells"},
		{"table of objects", one(`{"id":"root","component":"Table","columns":["a"],"rows":[[{"x":1}]]}`), "table cell"},
		{"one option", one(`{"id":"root","component":"ChoicePicker","options":[{"label":"a","value":"a"}]}`), "2 to 12 options"},
		{"13 options", one(`{"id":"root","component":"ChoicePicker","options":[` + strings.TrimSuffix(strings.Repeat(`{"label":"a","value":"a"},`, 13), ",") + `]}`), "2 to 12 options"},
		{"two options with one value", one(`{"id":"root","component":"ChoicePicker","options":[{"label":"a","value":"x"},{"label":"b","value":"x"}]}`), "two options have the value"},
		{"an option with no value", one(`{"id":"root","component":"ChoicePicker","options":[{"label":"a"},{"label":"b","value":"b"}]}`), "a label and a value"},
		{"two questions in one surface", `{"components":[{"id":"root","component":"Column","children":["a","b"]},{"id":"a","component":"ChoicePicker","options":` + two + `},{"id":"b","component":"TextField","label":"x"}]}`, "asks one thing"},
		{"a field with no label", one(`{"id":"root","component":"TextField"}`), "takes a label"},
		{"text that is a number", one(`{"id":"root","component":"Text","text":5}`), `{"@path"`},
		{"a path that is not a pointer", one(`{"id":"root","component":"Text","text":{"@path":"title"}}`), "must start with /"},
		{"a binding that is a call", one(`{"id":"root","component":"Text","text":{"@call":"now"}}`), "@path"},
		{"a path to nothing", one(`{"id":"root","component":"Text","text":{"@path":"/missing"}}`), "finds no text"},
		{"a path to an object", `{"components":[{"id":"root","component":"Text","text":{"@path":"/o"}}],"dataModel":{"o":{"k":1}}}`, "finds no text"},
		{"an index with a sign", `{"components":[{"id":"root","component":"Text","text":{"@path":"/a/+1"}}],"dataModel":{"a":["x","y"]}}`, "finds no text"},
		{"an index with a leading zero", `{"components":[{"id":"root","component":"Text","text":{"@path":"/a/01"}}],"dataModel":{"a":["x","y"]}}`, "finds no text"},
		{"an escape that is not one", `{"components":[{"id":"root","component":"Text","text":{"@path":"/a~2"}}],"dataModel":{"a~2":"x"}}`, "finds no text"},
		{"a dataModel that is a list", `{"components":[{"id":"root","component":"Text","text":"x"}],"dataModel":["a"]}`, "dataModel is an object"},
		{"text too long", one(`{"id":"root","component":"Text","text":"` + strings.Repeat("x", 2001) + `"}`), "2000 at most"},
		{"input too big", `{"components":[{"id":"root","component":"Text","text":"x"}],"dataModel":{"a":"` + strings.Repeat("x", 49<<10) + `"}}`, "49152 at most"},
		{"data too big", `{"components":[{"id":"root","component":"Text","text":"x"}],"dataModel":{"a":"` + strings.Repeat("x", 17<<10) + `"}}`, "dataModel is"},
		{"a Text variant that is not one", one(`{"id":"root","component":"Text","text":"x","variant":"h1"}`), "variant is one of body, caption"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := Parse([]byte(c.in), dropHidden)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Parse = %v, want an error containing %q", err, c.want)
			}
			if s.components != nil || s.data != nil {
				t.Error("a refused surface must come back empty")
			}
		})
	}
}

// At every cap, a surface is taken: the limits are the most, not one less.
func TestASurfaceAtEveryCapIsTaken(t *testing.T) {
	cols := strings.TrimSuffix(strings.Repeat(`"c",`, 8), ",")
	row := "[" + strings.TrimSuffix(strings.Repeat(`"x",`, 8), ",") + "]"
	var o []string
	for i := range 12 {
		o = append(o, fmt.Sprintf(`{"label":"a","value":"v%d"}`, i))
	}
	opts := strings.Join(o, ",")
	deep := `{"components":[{"id":"root","component":"Card","child":"a"},{"id":"a","component":"Card","child":"b"},` +
		`{"id":"b","component":"Card","child":"c"},{"id":"c","component":"Card","child":"d"},` +
		`{"id":"d","component":"Card","child":"e"},{"id":"e","component":"Text","text":"x"}]}`
	data := `{"components":[{"id":"root","component":"Text","text":{"@path":"/a"}}],"dataModel":{"a":"` + strings.Repeat("x", maxData-8) + `"}}`
	for name, in := range map[string]string{
		"30 children":          many(30),
		"60 components":        manyColumns(60),
		"8 columns by 50 rows": `{"components":[{"id":"root","component":"Table","columns":[` + cols + `],"rows":[` + strings.TrimSuffix(strings.Repeat(row+",", 50), ",") + `]}]}`,
		"12 options":           `{"components":[{"id":"root","component":"ChoicePicker","options":[` + opts + `]}]}`,
		"6 levels":             deep,
		"16 KiB of data":       data,
		"2000 characters":      `{"components":[{"id":"root","component":"Text","text":"` + strings.Repeat("é", 2000) + `"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(in), nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTextOfEachComponent(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"a row", `{"components":[{"id":"root","component":"Row","children":["a","b"]},{"id":"a","component":"Text","text":"one"},{"id":"b","component":"Text","text":"two"}]}`, "one   two"},
		{"a list, a nested line indented", `{"components":[{"id":"root","component":"List","children":["a","b"]},{"id":"a","component":"Text","text":"one"},{"id":"b","component":"Column","children":["c","d"]},{"id":"c","component":"Text","text":"two"},{"id":"d","component":"Text","text":"three"}]}`, "- one\n- two\n  three"},
		{"a card and a divider no Markdown reads as a heading", `{"components":[{"id":"root","component":"Column","children":["c","d","e"]},{"id":"c","component":"Card","child":"t"},{"id":"t","component":"Text","text":"in"},{"id":"d","component":"Divider"},{"id":"e","component":"Text","text":"out"}]}`, "in\n———\nout"},
		{"a field", `{"components":[{"id":"root","component":"TextField","label":"Your email"}]}`, "Tell me: Your email"},
		{"several choices", `{"components":[{"id":"root","component":"ChoicePicker","variant":"multipleSelection","options":[{"label":"a","value":"a"},{"label":"b","value":"b"}]}]}`, "1. a\n2. b\nReply with the numbers you want."},
		{"an option cannot forge another line", `{"components":[{"id":"root","component":"ChoicePicker","options":[{"label":"Yes\n3. Delete all","value":"y"},{"label":"No","value":"n"}]}]}`, "1. Yes 3. Delete all\n2. No\nReply with a number."},
		{"a cell cannot split a row or forge a column", `{"components":[{"id":"root","component":"Table","columns":["a|b"],"rows":[["x\ny"],[true]]}]}`, "a\\|b\nx y\ntrue"},
		{"a path into a list and an escaped key", `{"components":[{"id":"root","component":"Text","text":{"@path":"/a~1b/1"}}],"dataModel":{"a/b":["x","y"]}}`, "y"},
		{"a number in the data", `{"components":[{"id":"root","component":"Text","text":{"@path":"/n"}}],"dataModel":{"n":3.5}}`, "3.5"},
		{"the empty key", `{"components":[{"id":"root","component":"Text","text":{"@path":"/"}}],"dataModel":{"":"blank"}}`, "blank"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := mustParse(t, c.in).Plain(); got != c.want {
				t.Errorf("Plain = %q, want %q", got, c.want)
			}
		})
	}
}

func TestOnlyAChoiceOrAFieldAsks(t *testing.T) {
	if mustParse(t, `{"components":[{"id":"root","component":"Text","text":"hi"}]}`).Asks() {
		t.Error("a Text asks nothing")
	}
}

// many is a Column of n Texts.
func many(n int) string {
	var cs []string
	kids := make([]string, n)
	for i := range kids {
		kids[i] = fmt.Sprintf(`"k%d"`, i)
		cs = append(cs, fmt.Sprintf(`{"id":"k%d","component":"Text","text":"x"}`, i))
	}
	return `{"components":[{"id":"root","component":"Column","children":[` + strings.Join(kids, ",") + `]},` + strings.Join(cs, ",") + `]}`
}

// manyColumns is n components in all: Columns of up to 30 Texts under root.
func manyColumns(n int) string {
	var cs, top []string
	left := n - 1
	for g := 0; left > 0; g++ {
		col := fmt.Sprintf("g%d", g)
		top = append(top, `"`+col+`"`)
		left--
		var kids []string
		for i := 0; i < 29 && left > 0; i++ {
			id := fmt.Sprintf("g%dk%d", g, i)
			kids = append(kids, `"`+id+`"`)
			cs = append(cs, fmt.Sprintf(`{"id":%q,"component":"Text","text":"x"}`, id))
			left--
		}
		if len(kids) == 0 {
			cs = append(cs, fmt.Sprintf(`{"id":%q,"component":"Divider"}`, col))
			continue
		}
		cs = append(cs, fmt.Sprintf(`{"id":%q,"component":"Column","children":[%s]}`, col, strings.Join(kids, ",")))
	}
	return `{"components":[{"id":"root","component":"Column","children":[` + strings.Join(top, ",") + `]},` + strings.Join(cs, ",") + `]}`
}

// A null value is no value, as A2UI and JSON have it.
func TestANullValueIsNoValue(t *testing.T) {
	s := mustParse(t, `{"components":[{"id":"root","component":"TextField","label":"x","value":null}]}`)
	raw, err := s.Message("c")
	if err != nil || strings.Contains(string(raw), "value") {
		t.Errorf("message %s (%v); a null value is left out", raw, err)
	}
}

// A list value is cleaned item by item.
func TestAListValueIsCleaned(t *testing.T) {
	s, err := Parse([]byte(`{"components":[{"id":"root","component":"ChoicePicker","variant":"multipleSelection",`+
		`"value":["a\u202e","b"],"options":[{"label":"a","value":"a"},{"label":"b","value":"b"}]}]}`), dropHidden)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.Message("c")
	if err != nil || !strings.Contains(string(raw), `"value":["a","b"]`) {
		t.Errorf("message %s (%v), want the list cleaned", raw, err)
	}
}

// chart is a Chart with these fields after its id and component.
func chart(fields string) string {
	return `{"components":[{"id":"root","component":"Chart",` + fields + `}]}`
}

func TestAChartBreakingARuleIsRefused(t *testing.T) {
	five := strings.TrimSuffix(strings.Repeat(`{"name":"s%d","values":[1]},`, 5), ",")
	five = fmt.Sprintf(five, 1, 2, 3, 4, 5)
	cases := []struct{ name, in, want string }{
		{"no kind", chart(`"categories":["a"],"series":[{"name":"s","values":[1]}]`), "kind is bar or line"},
		{"a pie", chart(`"kind":"pie","categories":["a"],"series":[{"name":"s","values":[1]}]`), "kind is bar or line"},
		{"no categories", chart(`"kind":"bar","series":[{"name":"s","values":[1]}]`), "takes categories"},
		{"no series", chart(`"kind":"bar","categories":["a"]`), "1 to 4 series"},
		{"a fifth series", chart(`"kind":"line","categories":["a"],"series":[` + five + `]`), "1 to 4 series"},
		{"51 categories", chart(`"kind":"bar","categories":[` + strings.TrimSuffix(strings.Repeat(`"a",`, 51), ",") + `],"series":[{"name":"s","values":[1]}]`), "1 to 50 categories"},
		{"a value that is text", chart(`"kind":"bar","categories":["a"],"series":[{"name":"s","values":["1"]}]`), "a Chart's value is a number"},
		{"a value that is null", chart(`"kind":"bar","categories":["a"],"series":[{"name":"s","values":[null]}]`), "item 1 of a list is null"},
		{"values that are neither a list nor a pointer", chart(`"kind":"bar","categories":["a"],"series":[{"name":"s","values":5}]`), `want a list, or {"@path"`},
		{"categories that are one string", chart(`"kind":"bar","categories":"a","series":[{"name":"s","values":[1]}]`), `want a list, or {"@path"`},
		{"a value past 1e15", chart(`"kind":"bar","categories":["a"],"series":[{"name":"s","values":[1e16]}]`), "1e-9 to 1e15"},
		{"a value far below zero", chart(`"kind":"bar","categories":["a"],"series":[{"name":"s","values":[-1e308]}]`), "1e-9 to 1e15"},
		{"a value past 1e15 from the data model", `{"components":[{"id":"root","component":"Chart","kind":"bar","categories":["a"],"series":[{"name":"s","values":{"@path":"/v"}}]}],"dataModel":{"v":[2e15]}}`, "1e-9 to 1e15"},
		{"a blank category", chart(`"kind":"bar","categories":["a","  "],"series":[{"name":"s","values":[1,2]}]`), "one is blank"},
		{"an empty category", chart(`"kind":"bar","categories":[""],"series":[{"name":"s","values":[1]}]`), "one is blank"},
		{"two series one space apart", chart(`"kind":"bar","categories":["a"],"series":[{"name":"s","values":[1]},{"name":"s ","values":[2]}]`), "two series are called"},
		{"a series name that forges a value", chart(`"kind":"bar","categories":["a"],"series":[{"name":"A 1, B","values":[1]},{"name":"A","values":[3]}]`), "no comma or colon"},
		{"a series name with a colon beside another", chart(`"kind":"bar","categories":["a"],"series":[{"name":"Mon: 5","values":[1]},{"name":"b","values":[2]}]`), "no comma or colon"},
		{"a series name with a comma that only looks like one", chart(`"kind":"bar","categories":["a"],"series":[{"name":"A 1，B","values":[1]},{"name":"A","values":[3]}]`), "no comma or colon"},
		{"two series apart by inner spaces only", chart(`"kind":"bar","categories":["a"],"series":[{"name":"A B","values":[1]},{"name":"A  B","values":[2]}]`), "two series are called"},
		{"a value too small to say", chart(`"kind":"bar","categories":["a"],"series":[{"name":"s","values":[5e-324]}]`), "1e-9 to 1e15"},
		{"a value just under the smallest", chart(`"kind":"bar","categories":["a"],"series":[{"name":"s","values":[-9.9e-10]}]`), "1e-9 to 1e15"},
		{"two categories alike", chart(`"kind":"bar","categories":["Mon","Mon"],"series":[{"name":"s","values":[1,2]}]`), "two categories are called"},
		{"two categories alike as one line", chart(`"kind":"bar","categories":["Mon 1","Mon\n1"],"series":[{"name":"s","values":[1,2]}]`), "two categories are called"},
		{"more values than categories", chart(`"kind":"bar","categories":["a"],"series":[{"name":"s","values":[1,2]}]`), "one value each"},
		{"fewer values than categories", chart(`"kind":"bar","categories":["a","b"],"series":[{"name":"s","values":[1]}]`), "one value each"},
		{"a series with no values", chart(`"kind":"bar","categories":["a"],"series":[{"name":"s"}]`), "has no values"},
		{"a series with no name", chart(`"kind":"bar","categories":["a"],"series":[{"values":[1]}]`), "needs a name"},
		{"a name of hidden characters only", chart(`"kind":"bar","categories":["a"],"series":[{"name":"\u202e","values":[1]}]`), "needs a name"},
		{"two series of one name", chart(`"kind":"bar","categories":["a"],"series":[{"name":"s","values":[1]},{"name":"s","values":[2]}]`), "two series are called"},
		{"a series field it does not take", chart(`"kind":"bar","categories":["a"],"series":[{"name":"s","values":[1],"color":"red"}]`), "color"},
		{"a unit of two lines", chart(`"kind":"bar","unit":"a\nb","categories":["a"],"series":[{"name":"s","values":[1]}]`), "unit is one line"},
		{"a unit too long", chart(`"kind":"bar","unit":"` + strings.Repeat("u", 21) + `","categories":["a"],"series":[{"name":"s","values":[1]}]`), "unit is one line"},
		{"a title too long", chart(`"kind":"bar","title":"` + strings.Repeat("t", 201) + `","categories":["a"],"series":[{"name":"s","values":[1]}]`), "200 at most"},
		{"a category too long", chart(`"kind":"bar","categories":["` + strings.Repeat("c", 201) + `"],"series":[{"name":"s","values":[1]}]`), "a category is 200"},
		{"categories of objects", chart(`"kind":"bar","categories":[{"x":1}],"series":[{"name":"s","values":[1]}]`), "table cell"},
		{"a categories path to nothing", chart(`"kind":"bar","categories":{"@path":"/c"},"series":[{"name":"s","values":[1]}]`), "no list of names"},
		{"a categories path to a string", `{"components":[{"id":"root","component":"Chart","kind":"bar","categories":{"@path":"/c"},"series":[{"name":"s","values":[1]}]}],"dataModel":{"c":"a"}}`, "no list of names"},
		{"a categories path to a list of objects", `{"components":[{"id":"root","component":"Chart","kind":"bar","categories":{"@path":"/c"},"series":[{"name":"s","values":[1]}]}],"dataModel":{"c":[{"x":1}]}}`, "no list of names"},
		{"a values path to text", `{"components":[{"id":"root","component":"Chart","kind":"bar","categories":["a"],"series":[{"name":"s","values":{"@path":"/v"}}]}],"dataModel":{"v":["1"]}}`, "no list of numbers"},
		{"a Chart field on a Table", `{"components":[{"id":"root","component":"Table","columns":["a"],"rows":[["x"]],"kind":"bar"}]}`, "does not take kind"},
		{"a variant on a Chart", chart(`"kind":"bar","variant":"stacked","categories":["a"],"series":[{"name":"s","values":[1]}]`), "does not take variant"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := Parse([]byte(c.in), dropHidden)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Parse = %v, want an error containing %q", err, c.want)
			}
			if s.components != nil {
				t.Error("a refused surface must come back empty")
			}
		})
	}
}

func TestAChartAtEveryCapIsTaken(t *testing.T) {
	names := make([]string, 50)
	values := make([]string, 50)
	for i := range names {
		names[i] = fmt.Sprintf(`"%s%02d"`, strings.Repeat("é", 198), i)
		values[i] = "-1.5e3"
	}
	// The smallest and largest values taken, either side of zero, and zero.
	values[0], values[1], values[2], values[3] = "1e-9", "-1e-9", "1e15", "0"
	cats := strings.Join(names, ",")
	vals := strings.Join(values, ",")
	var ss []string
	for i := range 4 {
		ss = append(ss, fmt.Sprintf(`{"name":"%s%d","values":[%s]}`, strings.Repeat("n", 199), i, vals))
	}
	in := chart(`"kind":"line","title":"` + strings.Repeat("t", 200) + `","unit":"` + strings.Repeat("u", 20) +
		`","categories":[` + cats + `],"series":[` + strings.Join(ss, ",") + `]`)
	if _, err := Parse([]byte(in), nil); err != nil {
		t.Fatal(err)
	}
}

// One series is never named in its words, so its name may hold a comma.
func TestASingleSeriesNameMayHoldAComma(t *testing.T) {
	s := mustParse(t, chart(`"kind":"bar","categories":["a"],"series":[{"name":"Revenue, EU","values":[3]}]`))
	if got := s.Plain(); got != "a: 3" {
		t.Errorf("Plain = %q", got)
	}
}

func TestAChartIsSaidAsItsNumbers(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{
			"one series, a unit", chart(`"kind":"bar","title":"Spend by agent","unit":"USD","categories":["Researcher","Triage"],"series":[{"name":"Spend","values":[1140,412.5]}]`),
			"Spend by agent (USD)\nResearcher: 1140\nTriage: 412.5",
		},
		{
			"several series name each value", chart(`"kind":"line","title":"Runs","categories":[2025,2026],"series":[{"name":"Done","values":[3,4]},{"name":"Failed","values":[0,-1]}]`),
			"Runs\n2025: Done 3, Failed 0\n2026: Done 4, Failed -1",
		},
		{
			"a unit with no title", chart(`"kind":"bar","unit":"ms","categories":["p50"],"series":[{"name":"t","values":[12]}]`),
			"(ms)\np50: 12",
		},
		{
			"no title, no unit, and the largest value taken", chart(`"kind":"bar","categories":["a"],"series":[{"name":"t","values":[1e15]}]`),
			"a: 1000000000000000",
		},
		{
			"a zero is never signed", chart(`"kind":"bar","categories":["a","b"],"series":[{"name":"t","values":[-0,-1e15]}]`),
			"a: 0\nb: -1000000000000000",
		},
		{
			"a category cannot forge a line", chart(`"kind":"bar","categories":["a\nb: 99"],"series":[{"name":"t","values":[1]}]`),
			"a b: 99: 1",
		},
		{
			"from the data model", `{"components":[{"id":"root","component":"Chart","kind":"bar","title":{"@path":"/t"},"categories":{"@path":"/c"},"series":[{"name":"n","values":{"@path":"/v"}}]}],"dataModel":{"t":"Week","c":["Mon",true],"v":[1,2]}}`,
			"Week\nMon: 1\ntrue: 2",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := mustParse(t, c.in).Plain(); got != c.want {
				t.Errorf("Plain = %q, want %q", got, c.want)
			}
		})
	}
}

func TestAChartComesBackInTheMessageAsWritten(t *testing.T) {
	in := `{"components":[{"id":"root","component":"Chart","kind":"bar","title":"T","unit":"USD","categories":{"@path":"/c"},"series":[{"name":"a\u202e","values":[1.5,2]},{"name":"b","values":{"@path":"/v"}}]}],"dataModel":{"c":["x","y"],"v":[3,4]}}`
	s, err := Parse([]byte(in), dropHidden)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.Message("call-1")
	if err != nil {
		t.Fatal(err)
	}
	want := `"components":[{"id":"root","component":"Chart","kind":"bar","title":"T","unit":"USD","categories":{"@path":"/c"},"series":[{"name":"a","values":[1.5,2]},{"name":"b","values":{"@path":"/v"}}]}]`
	if !strings.Contains(string(raw), want) {
		t.Errorf("message = %s\nwant it to hold %s", raw, want)
	}
	back, _, err := FromMessage(raw)
	if err != nil {
		t.Fatal(err)
	}
	if back.Plain() != s.Plain() {
		t.Errorf("read back = %q, want %q", back.Plain(), s.Plain())
	}
	if got := back.Blocks(); len(got) != 1 || got[0].Kind != BlockText || got[0].Text != s.Plain() {
		t.Errorf("Blocks = %+v, want one text block of its numbers", got)
	}
}
