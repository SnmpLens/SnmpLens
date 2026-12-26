package app

import (
	"reflect"
	"strings"
	"testing"

	"SnmpLens/internal/team"
)

func divided(t *testing.T, key, text string) parts {
	t.Helper()
	doc, err := team.Read(text)
	if err != nil {
		t.Fatal(err)
	}
	return teamDocuments[key].split(doc)
}

func written(t *testing.T, doc map[string]any) string {
	t.Helper()
	s, err := team.Write(doc)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// What a team shares and what is a person's are the whole document, divided and
// put together again.
func TestATeamsDocumentsAreDividedAndPutTogether(t *testing.T) {
	for key, c := range map[string]struct{ whole, team, own, of string }{
		settingsKey: {
			whole: `{"autoGetEnabled":true,"community":"enc:x","monitor":{"alertSound":true},"targets":"10.0.0.1 # core\n//10.0.0.2","theme":"dark","timeout":5,"traps":{"nativeNotifications":false,"persist":true}}`,
			team:  `{"community":"enc:x","monitor":{},"targets":"10.0.0.1 # core\n10.0.0.2","timeout":5,"traps":{"persist":true}}`,
			own:   `{"autoGetEnabled":true,"monitor":{"alertSound":true},"theme":"dark","traps":{"nativeNotifications":false}}`,
			of:    `{"off":["10.0.0.2"]}`,
		},
		mapsKey: {
			whole: `{"every":60,"maps":[{"core":true,"depth":2,"group":"site","id":"1","layers":["vpn"],"others":{"network":{"h":900,"w":1400}},"shape":"star","spots":{"10.0.0.1":{"x":12.5,"y":7}},"w":1200},{"id":"2","w":800}],"shown":"2"}`,
			team:  `{"every":60,"maps":[{"depth":2,"id":"1","others":{"network":{"h":900,"w":1400},"site core":{"shape":"star","spots":{"10.0.0.1":{"x":12.5,"y":7}},"w":1200}}},{"id":"2","others":{"network":{"w":800}}}]}`,
			own:   `{}`,
			of:    `{"looks":{"1":{"core":true,"group":"site","layers":["vpn"]}},"shown":"2"}`,
		},
	} {
		p := divided(t, key, c.whole)
		for what, got := range map[string][2]string{"the team's": {written(t, p.team), c.team}, "one's own": {written(t, p.own), c.own}, "one's own of the server": {written(t, p.of), c.of}} {
			if got[0] != got[1] {
				t.Errorf("%s: %s is\n%s\nand not\n%s", key, what, got[0], got[1])
			}
		}
		if got := written(t, teamDocuments[key].join(p)); got != c.whole {
			t.Errorf("%s put together is\n%s\nand not\n%s", key, got, c.whole)
		}
		// Somebody else, who has chosen nothing.
		if p := divided(t, key, written(t, teamDocuments[key].join(parts{team: divided(t, key, c.whole).team}))); written(t, p.team) != c.team || len(p.of)+len(p.own) != 0 {
			t.Errorf("%s: for whoever has chosen nothing: %s", key, written(t, p.team))
		}
	}
}

// Looking at a map another way changes nothing of the team's.
func TestAViewIsNobodyElses(t *testing.T) {
	before := `{"maps":[{"id":"1","others":{"site":{"shape":"tree"}},"spots":{"a":{"x":1,"y":2}},"w":100}]}`
	after := `{"maps":[{"group":"site","id":"1","others":{"network":{"spots":{"a":{"x":1,"y":2}},"w":100}},"shape":"tree"}],"shown":"1"}`
	a, b := divided(t, mapsKey, before), divided(t, mapsKey, after)
	if !reflect.DeepEqual(a.team, b.team) {
		t.Errorf("%s\nis no longer\n%s", written(t, b.team), written(t, a.team))
	}
}

// Naming and arranging is an operator's; anything that says who is asked, how or
// as whom is not, however it is written.
func TestWhatArranges(t *testing.T) {
	listed := func(a string) bool { return a == "10.0.0.1" }
	shape := teamDocuments[settingsKey].shape
	was := `{"targets":"10.0.0.1 # core\n10.0.0.3","targetGroups":[{"id":"default","name":"Default"}],"port":161}`
	for what, c := range map[string]struct {
		is   string
		want bool
	}{
		"naming":        {`{"targets":"10.0.0.1 # the core\n10.0.0.3","targetGroups":[{"id":"default","name":"Default"}],"port":161}`, true},
		"a place":       {`{"targets":"10.0.0.1 # core\n10.0.0.3","targetLocations":{"10.0.0.1":{"site":"Lyon"}},"targetGroups":[{"id":"default","name":"Default"}],"port":161}`, true},
		"a group":       {`{"targets":"10.0.0.1 # core\n10.0.0.3","targetGroups":[{"id":"default","name":"Default"},{"id":"g","name":"Lyon"}],"port":161}`, true},
		"the order":     {`{"targets":"10.0.0.3\n10.0.0.1 # core","targetGroups":[{"id":"default","name":"Default"}],"port":161}`, true},
		"adding":        {`{"targets":"10.0.0.1 # core\n10.0.0.3\n10.0.0.9","targetGroups":[{"id":"default","name":"Default"}],"port":161}`, false},
		"taking away":   {`{"targets":"10.0.0.3","targetGroups":[{"id":"default","name":"Default"}],"port":161}`, false},
		"another one":   {`{"targets":"10.0.0.9 # core\n10.0.0.3","targetGroups":[{"id":"default","name":"Default"}],"port":161}`, false},
		"another port":  {`{"targets":"10.0.0.1:1161 # core\n10.0.0.3","targetGroups":[{"id":"default","name":"Default"}],"port":161}`, false},
		"the port":      {`{"targets":"10.0.0.1 # core\n10.0.0.3","targetGroups":[{"id":"default","name":"Default"}],"port":162}`, false},
		"identifiers":   {`{"targets":"10.0.0.1 # core\n10.0.0.3","targetGroups":[{"id":"default","name":"Default"}],"port":161,"community":"x"}`, false},
		"an overriding": {`{"targets":"10.0.0.1 # core\n10.0.0.3","targetGroups":[{"id":"default","name":"Default"}],"port":161,"targetOverrides":{"10.0.0.1":{"port":1}}}`, false},
	} {
		edits, err := shape.Diff(was, c.is)
		if err != nil || len(edits) == 0 {
			t.Fatalf("%s: %v, %v", what, edits, err)
		}
		got := true
		for _, e := range edits {
			got = got && arranges(settingsKey, e, listed)
			if personal(settingsKey, e) {
				t.Errorf("%s: %v is taken for a person's", what, e)
			}
		}
		if got != c.want {
			t.Errorf("%s, %v: arranging is %v", what, edits, got)
		}
	}
	// The same said by hand.
	step := func(f string) team.Step { return team.Step{Field: f} }
	for _, e := range []team.Edit{
		{}, {Path: []team.Step{step("targets")}, Value: []byte(`"10.0.0.9"`)},
		{Path: []team.Step{step("targets"), {Element: "10.0.0.9"}}, Value: []byte(`"10.0.0.9"`)},
		{Path: []team.Step{step("targets"), {Element: "10.0.0.1"}}},
	} {
		if arranges(settingsKey, e, listed) {
			t.Errorf("%v is taken for arranging", e)
		}
	}
}

// What is a person's is refused as somebody else's change, whoever makes it.
func TestWhatIsAPersons(t *testing.T) {
	path := func(at string) (p []team.Step) {
		for _, f := range strings.Split(at, "/") {
			if id, ok := strings.CutPrefix(f, "="); ok {
				p = append(p, team.Step{Element: id})
			} else {
				p = append(p, team.Step{Field: f})
			}
		}
		return p
	}
	for at, want := range map[string]bool{
		"settings theme": true, "settings monitor/alertSound": true, "settings updates/autoCheck": true,
		"settings monitor": false, "settings traps/persist": false, "settings themes": false,
		"maps shown": true, "maps maps/=1/group": true, "maps maps/=1/layers/=vpn": true, "maps maps/=1/spots/a": true,
		"maps maps/=1/others/site/spots/a": false, "maps maps/=1/name": false, "maps names/x": false, "maps every": false,
	} {
		doc, p, _ := strings.Cut(at, " ")
		key := map[string]string{"settings": settingsKey, "maps": mapsKey}[doc]
		if got := personal(key, team.Edit{Path: path(p)}); got != want {
			t.Errorf("%s: a person's is %v", at, got)
		}
	}
}
