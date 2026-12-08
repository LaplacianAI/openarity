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

func TestASurfaceIsSaidInPlainText(t *testing.T) {
	s, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := "Spend this week\nAgent | Spent\nTriage | 12\nDigest | 41k\nPause Digest?\n1. Yes\n2. No\nReply with a number."
	if got := s.Plain(); got != want {
		t.Errorf("Plain =\n%s\nwant\n%s", got, want)
	}
	if !s.Asks() {
		t.Error("a surface with a ChoicePicker asks")
	}
}

func TestTheMessageIsA2UIAndTheComponentsComeBackAsChecked(t *testing.T) {
	s, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.Message("call-1")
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

func TestEveryRuleRefusesWhatItGuards(t *testing.T) {
	root := func(rest string) string {
		return `{"components":[{"id":"root","component":"Column","children":["a"]},` + rest + `]}`
	}
	many := func(n int) string {
		var cs []string
		kids := make([]string, n)
		for i := range kids {
			kids[i] = fmt.Sprintf(`"k%d"`, i)
			cs = append(cs, fmt.Sprintf(`{"id":"k%d","component":"Text","text":"x"}`, i))
		}
		return `{"components":[{"id":"root","component":"Column","children":[` + strings.Join(kids, ",") + `]},` + strings.Join(cs, ",") + `]}`
	}
	deep := `{"components":[{"id":"root","component":"Card","child":"a"},{"id":"a","component":"Card","child":"b"},` +
		`{"id":"b","component":"Card","child":"c"},{"id":"c","component":"Card","child":"d"},` +
		`{"id":"d","component":"Card","child":"e"},{"id":"e","component":"Card","child":"f"},` +
		`{"id":"f","component":"Card","child":"g"},{"id":"g","component":"Text","text":"x"}]}`
	cases := []struct{ name, in, want string }{
		{"no components", `{"components":[]}`, "no components"},
		{"unknown top field", `{"components":[{"id":"root","component":"Text","text":"x"}],"html":"<b>"}`, "html"},
		{"unknown component", `{"components":[{"id":"root","component":"Image","text":"x"}]}`, "not a component here"},
		{"an image's address has no field to hide in", `{"components":[{"id":"root","component":"Text","text":"x","url":"http://e"}]}`, "url"},
		{"a field of another type", `{"components":[{"id":"root","component":"Text","text":"x","columns":["a"]}]}`, "does not take columns"},
		{"no root", `{"components":[{"id":"a","component":"Text","text":"x"}]}`, `"root"`},
		{"dangling child", root(`{"id":"b","component":"Text","text":"x"}`), `"a" is named as a child`},
		{"orphan", `{"components":[{"id":"root","component":"Text","text":"x"},{"id":"z","component":"Text","text":"y"}]}`, "not under root"},
		{"two parents", `{"components":[{"id":"root","component":"Column","children":["a","a"]},{"id":"a","component":"Text","text":"x"}]}`, "two parents"},
		{"a cycle", `{"components":[{"id":"root","component":"Card","child":"root"}]}`, "two parents"},
		{"duplicate id", `{"components":[{"id":"root","component":"Text","text":"x"},{"id":"root","component":"Text","text":"y"}]}`, "unique"},
		{"too deep", deep, "nests deeper"},
		{"too many children", many(31), "1 to 30 children"},
		{"too many components", many(60), "at most"},
		{"table row of the wrong width", `{"components":[{"id":"root","component":"Table","columns":["a","b"],"rows":[["x"]]}]}`, "row 1 has 1 cells"},
		{"table of objects", `{"components":[{"id":"root","component":"Table","columns":["a"],"rows":[[{"x":1}]]}]}`, "table cell"},
		{"one option", `{"components":[{"id":"root","component":"ChoicePicker","options":[{"label":"a","value":"a"}]}]}`, "2 to 12 options"},
		{"a field with no label", `{"components":[{"id":"root","component":"TextField"}]}`, "takes a label"},
		{"a path that is not a pointer", `{"components":[{"id":"root","component":"Text","text":{"@path":"title"}}]}`, "must start with /"},
		{"a binding that is a call", `{"components":[{"id":"root","component":"Text","text":{"@call":"now"}}]}`, "@path"},
		{"text too long", `{"components":[{"id":"root","component":"Text","text":"` + strings.Repeat("x", 2001) + `"}]}`, "2000 at most"},
		{"input too big", `{"components":[{"id":"root","component":"Text","text":"x"}],"dataModel":{"a":"` + strings.Repeat("x", 49<<10) + `"}}`, "at most"},
		{"data too big", `{"components":[{"id":"root","component":"Text","text":"x"}],"dataModel":{"a":"` + strings.Repeat("x", 17<<10) + `"}}`, "dataModel is"},
		{"a Text variant that is not one", `{"components":[{"id":"root","component":"Text","text":"x","variant":"h1"}]}`, "variant"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.in))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Parse = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

func TestTextOfEachComponent(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"a row", `{"components":[{"id":"root","component":"Row","children":["a","b"]},{"id":"a","component":"Text","text":"one"},{"id":"b","component":"Text","text":"two"}]}`, "one   two"},
		{"a list, a nested line indented", `{"components":[{"id":"root","component":"List","children":["a","b"]},{"id":"a","component":"Text","text":"one"},{"id":"b","component":"Column","children":["c","d"]},{"id":"c","component":"Text","text":"two"},{"id":"d","component":"Text","text":"three"}]}`, "- one\n- two\n  three"},
		{"a card and a divider", `{"components":[{"id":"root","component":"Column","children":["c","d","e"]},{"id":"c","component":"Card","child":"t"},{"id":"t","component":"Text","text":"in"},{"id":"d","component":"Divider"},{"id":"e","component":"Text","text":"out"}]}`, "in\n---\nout"},
		{"a field", `{"components":[{"id":"root","component":"TextField","label":"Your email"}]}`, "Tell me: Your email"},
		{"several choices", `{"components":[{"id":"root","component":"ChoicePicker","variant":"multipleSelection","options":[{"label":"a","value":"a"},{"label":"b","value":"b"}]}]}`, "1. a\n2. b\nReply with the numbers you want."},
		{"a path into a list and an escaped key", `{"components":[{"id":"root","component":"Text","text":{"@path":"/a~1b/1"}}],"dataModel":{"a/b":["x","y"]}}`, "y"},
		{"a number in the data", `{"components":[{"id":"root","component":"Text","text":{"@path":"/n"}}],"dataModel":{"n":3.5}}`, "3.5"},
		{"a path to nothing", `{"components":[{"id":"root","component":"Text","text":{"@path":"/missing/deeper"}}]}`, ""},
		{"a path to an object", `{"components":[{"id":"root","component":"Text","text":{"@path":"/o"}}],"dataModel":{"o":{"k":1}}}`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := Parse([]byte(c.in))
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Plain(); got != c.want {
				t.Errorf("Plain = %q, want %q", got, c.want)
			}
		})
	}
}

func TestOnlyAChoiceOrAFieldAsks(t *testing.T) {
	s, err := Parse([]byte(`{"components":[{"id":"root","component":"Text","text":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.Asks() {
		t.Error("a Text asks nothing")
	}
}
