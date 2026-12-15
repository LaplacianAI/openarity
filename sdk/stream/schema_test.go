package stream

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type schemaDef struct {
	Required   []string                   `json:"required"`
	Properties map[string]json.RawMessage `json:"properties"`
}

func defs(t *testing.T) map[string]schemaDef {
	t.Helper()
	var s struct {
		Defs map[string]schemaDef `json:"$defs"`
	}
	if err := json.Unmarshal(Schema, &s); err != nil {
		t.Fatal(err)
	}
	return s.Defs
}

// The schema describes exactly the kinds there are: one added to the Go
// types and not to the schema, or the other way round, fails here.
func TestTheSchemaHasEveryKindAndNoOther(t *testing.T) {
	var got []string
	for name := range defs(t) {
		if name != "envelope" && name != "part" {
			got = append(got, name)
		}
	}
	var want []string
	for _, k := range Kinds() {
		want = append(want, string(k))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("the schema has %v, the catalog %v", got, want)
	}
}

// Each kind's properties are its Go fields' JSON names and the envelope's;
// its required ones are those Go always writes.
func TestTheSchemaMatchesEachEvent(t *testing.T) {
	all := defs(t)
	for _, e := range samples() {
		def := all[string(e.Kind())]
		checkFields(t, string(e.Kind()), def, reflect.TypeOf(e), "at", "run_id")
	}
	checkFields(t, "part", all["part"], reflect.TypeFor[Part]())
}

func checkFields(t *testing.T, name string, def schemaDef, typ reflect.Type, extra ...string) {
	t.Helper()
	var props, required []string
	for i := range typ.NumField() {
		tag := typ.Field(i).Tag.Get("json")
		field, opts, _ := strings.Cut(tag, ",")
		props = append(props, field)
		if !strings.Contains(opts, "omitempty") {
			required = append(required, field)
		}
	}
	props = append(props, extra...)
	var got []string
	for p := range def.Properties {
		got = append(got, p)
	}
	slices.Sort(got)
	slices.Sort(props)
	if !slices.Equal(got, props) {
		t.Errorf("%s: the schema has %v, Go has %v", name, got, props)
	}
	gotReq := slices.Clone(def.Required)
	slices.Sort(gotReq)
	slices.Sort(required)
	if !slices.Equal(gotReq, required) {
		t.Errorf("%s: the schema requires %v, Go always writes %v", name, gotReq, required)
	}
}

// property is what the schema says of one field's values.
type property struct {
	Type    json.RawMessage `json:"type"`
	Enum    []string        `json:"enum"`
	Pattern string          `json:"pattern"`
}

// holds is nil when v is a value p allows: of its type (or one of its
// types), one of its enum, matching its pattern.
func (p property) holds(v any) error {
	var types []string
	if len(p.Type) > 0 {
		if err := json.Unmarshal(p.Type, &types); err != nil {
			var one string
			if err := json.Unmarshal(p.Type, &one); err != nil {
				return err
			}
			types = []string{one}
		}
	}
	kind := "null"
	switch v.(type) {
	case string:
		kind = "string"
	case float64:
		kind = "number"
	case bool:
		kind = "boolean"
	case []any:
		kind = "array"
	case map[string]any:
		kind = "object"
	}
	if len(types) > 0 && !slices.Contains(types, kind) && (kind != "number" || !slices.Contains(types, "integer")) {
		return fmt.Errorf("a %s, where the schema takes %v", kind, types)
	}
	s, isString := v.(string)
	if len(p.Enum) > 0 && (!isString || !slices.Contains(p.Enum, s)) {
		return fmt.Errorf("%v, not one of %v", v, p.Enum)
	}
	if p.Pattern != "" && (!isString || !regexp.MustCompile(p.Pattern).MatchString(s)) {
		return fmt.Errorf("%v, not matching %s", v, p.Pattern)
	}
	return nil
}

// Each sample's values are what its schema allows: a value's type, its
// enum, its pattern. A field whose Go type writes what the schema refuses
// fails here, as a value no client can validate would.
func TestTheSamplesHoldToTheirSchema(t *testing.T) {
	all := defs(t)
	for _, e := range samples() {
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		for name, v := range fields {
			var p property
			if err := json.Unmarshal(all[string(e.Kind())].Properties[name], &p); err != nil {
				t.Fatalf("%s.%s: %v", e.Kind(), name, err)
			}
			if err := p.holds(v); err != nil {
				t.Errorf("%s.%s: %v", e.Kind(), name, err)
			}
		}
	}
}

// The value checks refuse what they should, a case each: a status not in
// its enum, a page not a SHA-256, an object where a string belongs, a null
// where a string belongs, and a string where an object belongs.
func TestTheSchemaChecksRefuseWhatTheSchemaDoes(t *testing.T) {
	all := defs(t)
	for name, tc := range map[string]struct {
		kind, field string
		v           any
	}{
		"a status not in the enum": {"app_called", "status", "maybe"},
		"a page not a SHA-256":     {"app", "page", "abc"},
		"an object for a string":   {"app", "tool", map[string]any{}},
		"a null for a string":      {"app", "tool", nil},
		"a string for an object":   {"app", "csp", "connect-src *"},
	} {
		var p property
		if err := json.Unmarshal(all[tc.kind].Properties[tc.field], &p); err != nil {
			t.Fatal(err)
		}
		if p.holds(tc.v) == nil {
			t.Errorf("%s: taken", name)
		}
	}
}
