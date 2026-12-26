package team

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func address(line string) string {
	line = strings.TrimPrefix(strings.TrimSpace(line), "//")
	line, _, _ = strings.Cut(line, "#")
	return strings.TrimSpace(line)
}

var tried = Shape{
	Lines:   map[string]func(string) string{"targets": address},
	Records: [][]string{{"maps", "*", "spots", "*"}},
}

func jsonOf(raw string, into *any) bool { return json.Unmarshal([]byte(raw), into) == nil }

func equal(a, b any) bool { return reflect.DeepEqual(a, b) }

func same(t *testing.T, got, want string) {
	t.Helper()
	var a, b any
	if !jsonOf(got, &a) || !jsonOf(want, &b) || !equal(a, b) {
		t.Errorf("it is\n %s\nand not\n %s", got, want)
	}
}

const start = `{"targets":"10.0.0.1 # core\n10.0.0.2","port":161,"names":{"n1":"Paris"},"big":12345678901234567890,
	"groups":[{"id":"g1","name":"Core"},{"id":"g2","name":"Access"}],
	"maps":[{"id":"m1","name":"All","devices":["a","b"],"spots":{"a":{"x":1,"y":2},"b":{"x":3,"y":4}}},{"id":"m2","name":"Lyon"}]}`

// with is start with each text replaced by the one after it.
func with(t *testing.T, pairs ...string) string {
	t.Helper()
	doc := start
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(doc, pairs[i]) {
			t.Fatalf("%q is not in the document", pairs[i])
		}
		doc = strings.Replace(doc, pairs[i], pairs[i+1], 1)
	}
	return doc
}

// What one person does is made to what the others have done meanwhile, in either
// order.
func TestChangesOfTwoPeopleAreBothMade(t *testing.T) {
	const lyon, groups = `,{"id":"m2","name":"Lyon"}`, `[{"id":"g1","name":"Core"},{"id":"g2","name":"Access"}]`
	for _, c := range []struct {
		what             string
		alice, bob, both []string
	}{
		{"two fields", []string{`161`, `1161`}, []string{`"n1":"Paris"`, `"n1":"Paris","n2":"Nice"`},
			[]string{`161`, `1161`, `"n1":"Paris"`, `"n1":"Paris","n2":"Nice"`}},
		{"two targets", []string{`# core`, `# the core`}, []string{`\n10.0.0.2"`, `\n//10.0.0.2\n10.0.0.3"`},
			[]string{`# core\n10.0.0.2"`, `# the core\n//10.0.0.2\n10.0.0.3"`}},
		{"a target gone and another added", []string{`\n10.0.0.2"`, `"`}, []string{`\n10.0.0.2"`, `\n10.0.0.2\n10.0.0.3"`},
			[]string{`\n10.0.0.2"`, `\n10.0.0.3"`}},
		{"two places of a map", []string{`"x":1`, `"x":10`}, []string{`"y":4`, `"y":40`}, []string{`"x":1`, `"x":10`, `"y":4`, `"y":40`}},
		{"a map renamed, another gone", []string{`"All"`, `"Everything"`}, []string{lyon, ``}, []string{`"All"`, `"Everything"`, lyon, ``}},
		{"a map gone while it is renamed", []string{`"name":"Lyon"`, `"name":"Lyons"`}, []string{lyon, ``}, []string{lyon, ``}},
		{"a device put on a map, one taken off", []string{`["a","b"]`, `["a","b","c"]`}, []string{`["a","b"]`, `["b"]`}, []string{`["a","b"]`, `["b","c"]`}},
		{"the last name gone, another given", []string{`"names":{"n1":"Paris"},`, ``}, []string{`"n1":"Paris"`, `"n1":"Paris","n2":"Nice"`},
			[]string{`"n1":"Paris"`, `"n2":"Nice"`}},
		{"a group moved, one renamed", []string{groups, `[{"id":"g2","name":"Access"},{"id":"g1","name":"Core"}]`}, []string{`"Access"`, `"Edge"`},
			[]string{groups, `[{"id":"g2","name":"Edge"},{"id":"g1","name":"Core"}]`}},
	} {
		t.Run(c.what, func(t *testing.T) {
			var did [2][]Edit
			for i, is := range []string{with(t, c.alice...), with(t, c.bob...)} {
				edits, err := tried.Diff(start, is)
				if err != nil {
					t.Fatal(err)
				}
				// As they cross.
				raw, err := json.Marshal(edits)
				if err == nil {
					err = json.Unmarshal(raw, &did[i])
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			for first := range did {
				doc, err := tried.Apply(start, did[first])
				if err == nil {
					doc, err = tried.Apply(doc, did[1-first])
				}
				if err != nil {
					t.Fatal(err)
				}
				same(t, doc, with(t, c.both...))
			}
		})
	}
}

// What changes nothing sends nothing, and a number stays the number it was.
func TestNothingChangedIsNothingSent(t *testing.T) {
	for _, is := range []string{start, strings.Replace(start, `"port":161`, `"port":161,"overrides":{},"list":[],"none":null`, 1)} {
		if edits, err := tried.Diff(start, is); err != nil || len(edits) != 0 {
			t.Errorf("%v, %v", edits, err)
		}
	}
	is, err := tried.Apply(start, []Edit{{Path: []Step{{Field: "port"}}, Value: json.RawMessage("1")}})
	if err != nil || !strings.Contains(is, "12345678901234567890") {
		t.Errorf("%s, %v", is, err)
	}
}

// An edit somebody wrote by hand changes what it names and nothing else, or
// nothing.
func TestAnEditIsHeldToWhatItNames(t *testing.T) {
	field := func(s string) Step { return Step{Field: s} }
	is := func(s string) Step { return Step{Element: s} }
	for _, e := range []Edit{
		{},
		{Path: []Step{is("x")}, Value: json.RawMessage("1")},
		{Path: []Step{field("targets")}, Value: json.RawMessage(`"10.0.0.9"`)},
		{Path: []Step{field("targets"), is("10.0.0.1")}, Value: json.RawMessage(`"10.0.0.9"`)},
		{Path: []Step{field("targets"), is("10.0.0.1")}, Value: json.RawMessage(`"10.0.0.1\n10.0.0.9"`)},
		{Path: []Step{field("targets"), is("10.0.0.1")}, Value: json.RawMessage(`7`)},
		{Path: []Step{field("groups"), is("g1")}, Value: json.RawMessage(`{"id":"g2"}`)},
		{Path: []Step{field("port"), field("x")}, Value: json.RawMessage("1")},
		{Path: []Step{field("names"), is("n1")}, Value: json.RawMessage(`"n1"`)},
		{Path: []Step{field("port")}, Value: json.RawMessage("{")},
	} {
		if doc, err := tried.Apply(start, []Edit{e}); err == nil {
			t.Errorf("%v gave %s", e, doc)
		}
	}
	for _, e := range []Edit{
		{Path: []Step{field("maps"), is("gone"), field("name")}, Value: json.RawMessage(`"x"`)},
		{Path: []Step{field("maps"), is("gone")}},
		{Path: []Step{field("nothing"), field("here")}},
		{Path: []Step{field("nothing")}, Order: []string{"x"}},
		{Path: []Step{field("groups")}, Order: []string{"nobody"}},
		{Path: []Step{field("targets"), is("10.0.0.9")}},
	} {
		doc, err := tried.Apply(start, []Edit{e})
		if err != nil {
			t.Errorf("%v: %v", e, err)
			continue
		}
		same(t, doc, start)
	}
	var s []Step
	for _, raw := range []string{`[{"is":""}]`, `[{}]`, `[7]`} {
		if err := json.Unmarshal([]byte(raw), &s); err == nil {
			t.Errorf("%s was read as %v", raw, s)
		}
	}
}

// What is changed goes a bounded way down, and what is wrong with a change is said without
// what it carries: that may be a password.
func TestAChangeThatIsNoneSaysWhere(t *testing.T) {
	steps := func(n int) []Step { return slices.Repeat([]Step{{Field: "a"}}, n) }
	if _, err := tried.Apply(`{}`, []Edit{{Path: steps(maxPath), Value: json.RawMessage("1")}}); err != nil {
		t.Errorf("as deep as it goes: %v", err)
	}
	_, err := tried.Apply(`{}`, []Edit{{Path: steps(10_000), Value: json.RawMessage(`"a secret"`)}})
	if err == nil || len(err.Error()) > 200 || strings.Contains(err.Error(), "secret") {
		t.Errorf("one without an end: %v", err)
	}
	_, err = tried.Apply(start, []Edit{{Path: []Step{{Field: "targets"}, {Element: "10.0.0.1"}}, Value: json.RawMessage(`"10.9.9.9 # a secret"`)}})
	if err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "10.0.0.1") {
		t.Errorf("a line that is another's: %v", err)
	}
}

// A text of one element a line is changed as a list is, whatever is done to it at once.
func TestManyChangesOfOneText(t *testing.T) {
	line := func(s string) json.RawMessage { raw, _ := json.Marshal(s); return raw }
	at := func(e string) []Step { return []Step{{Field: "targets"}, {Element: e}} }
	got, err := tried.Apply(`{"targets":"10.0.0.1 # a\n10.0.0.2 # b\n10.0.0.3 # c"}`, []Edit{
		{Path: at("10.0.0.2")},
		{Path: at("10.0.0.4"), Value: line("10.0.0.4 # d")},
		{Path: at("10.0.0.9")},
		{Path: at("10.0.0.4"), Value: line("10.0.0.4 # e")},
		{Path: []Step{{Field: "targets"}}, Order: []string{"10.0.0.4", "10.0.0.3"}},
		{Path: at("10.0.0.1"), Value: line("10.0.0.1 # f")},
		{Path: at("10.0.0.2"), Value: line("10.0.0.2 # back")},
		{Path: at("10.0.0.3")},
	})
	if want := `{"targets":"10.0.0.1 # f\n10.0.0.4 # e\n10.0.0.2 # back"}`; err != nil || got != want {
		t.Errorf("got %s, %v\nnot %s", got, err, want)
	}
}

func FuzzEdits(f *testing.F) {
	f.Add(start, strings.Replace(start, "Paris", "Lyon", 1))
	f.Add(`{}`, start)
	f.Add(start, `{}`)
	f.Add(`{"a":[1,2]}`, `{"a":["x","x"]}`)
	f.Fuzz(func(t *testing.T, was, is string) {
		edits, err := tried.Diff(was, is)
		if err != nil {
			return
		}
		got, err := tried.Apply(was, edits)
		if err != nil {
			t.Fatalf("%v: %v", edits, err)
		}
		// But for what an empty field and a line without an address do not say.
		if again, err := tried.Diff(got, is); err != nil || len(again) != 0 {
			t.Fatalf("was %s\nis  %s\ngot %s\nleft %v, %v", was, is, got, again, err)
		}
	})
}
