package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"SnmpLens/internal/team"
)

// A cable is known by either of its ports, however the other end writes it, and is said
// of once.
func TestWhatIsSaidOfACable(t *testing.T) {
	c := CableNotes{}
	a, b := CableEnd{"10.0.0.1", "Gi1/0/24"}, CableEnd{"10.0.0.2", "Te1/1/1"}
	if err := c.Say(CableNote{Type: " om4 ", ID: "LY-F-0024\n"}, a, b); err != nil {
		t.Fatal(err)
	}
	want := CableNote{Type: "OM4", ID: "LY-F-0024"}
	for _, ends := range [][]CableEnd{{a, b}, {b, a}, {{"10.0.0.1", "GigabitEthernet1/0/24"}}} {
		if got := c.Of(ends...); got != want {
			t.Errorf("by %v: %+v", ends, got)
		}
	}
	if got := c.Of(CableEnd{"10.0.0.1", "Gi1/0/2"}); got != (CableNote{}) {
		t.Errorf("another port has %+v", got)
	}
	// Said again from the other end, it stays where it is.
	want.ID = "LY-F-0025"
	if c.Say(want, b, a); len(c) != 1 || c.Of(a) != want {
		t.Errorf("%v", c)
	}
	if n := c.Readdress("10.0.0.1", "10.0.0.9"); n != 1 || c.Of(CableEnd{"10.0.0.9", "Gi1/0/24"}) != want || c.Readdress("10.0.0.", "x") != 0 {
		t.Errorf("after the address changed: %v", c)
	}
	if c.Say(CableNote{}, CableEnd{"10.0.0.9", "gi1/0/24"}); len(c) != 0 {
		t.Errorf("nothing said is kept: %v", c)
	}
	if err := c.Say(want); !errors.Is(err, ErrCableNowhere) {
		t.Errorf("a cable of no port: %v", err)
	}
	for i := range MaxCables {
		c[fmt.Sprintf("10.0.0.1|gi%d", i)] = want
	}
	if err := c.Say(want, b); !errors.Is(err, ErrTooManyCables) {
		t.Errorf("one more than there is room for: %v", err)
	}
	if err := c.Say(CableNote{ID: "x"}, CableEnd{"10.0.0.1", "Gi5"}); err != nil {
		t.Errorf("one of those there are, changed: %v", err)
	}
}

func TestTheCablesAreReadAsTheyMayHaveBeenWritten(t *testing.T) {
	long := strings.Repeat("é", 200)
	got := ReadCableNotes(`{"10.0.0.1|gi1/0/1":{"type":"cat6a","id":" A-1 "},"10.0.0.1|gi1/0/2":{"id":"` + long + `"},"10.0.0.1|gi1/0/3":{},"10.0.0.1|gi1/0/4":7,
		"nowhere":{"id":"x"},"|gi1":{"id":"x"},"10.0.0.2|":{"id":"x"},"[fe80::1]:161|et1":{"type":"MPO\ttrunk"}}`)
	want := CableNotes{"10.0.0.1|gi1/0/1": {Type: "Cat 6A", ID: "A-1"}, "10.0.0.1|gi1/0/2": {ID: strings.Repeat("é", maxCableText)}, "[fe80::1]:161|et1": {Type: "MPO trunk"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%v\nand not\n%v", got, want)
	}
	for _, raw := range []string{"", "[]", "{", "null"} {
		if got := ReadCableNotes(raw); got == nil || len(got) != 0 {
			t.Errorf("%q is %v", raw, got)
		}
	}
}

// Two people who describe two cables each keep what they wrote, and one who describes one
// that somebody else has just described changes it alone.
func TestTwoPeopleDescribeTheCables(t *testing.T) {
	shape := teamDocuments[cablesKey].shape
	was := `{"10.0.0.1|gi1":{"id":"A-1"}}`
	is := was
	for _, one := range []string{`{"10.0.0.1|gi1":{"id":"A-1","type":"OM4"},"10.0.0.1|gi2":{"id":"A-2"}}`, `{"10.0.0.1|gi1":{"id":"A-9"},"10.0.0.2|gi1":{"id":"B-1"}}`} {
		edits, err := shape.Diff(was, one)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range edits {
			if personal(cablesKey, e) || !arranges(cablesKey, e, nil) {
				t.Errorf("%v is not an operator's", e)
			}
		}
		if is, err = shape.Apply(is, edits); err != nil {
			t.Fatal(err)
		}
	}
	if want := `{"10.0.0.1|gi1":{"id":"A-9","type":"OM4"},"10.0.0.1|gi2":{"id":"A-2"},"10.0.0.2|gi1":{"id":"B-1"}}`; is != want {
		t.Errorf("together they are\n%s\nand not\n%s", is, want)
	}
}

// A window from before a cable had a type writes the plan it changes without it: what it
// does not know is not taken away, while a cable it takes off goes.
func TestAnEarlierWindowLeavesTheCablesOfAPlan(t *testing.T) {
	shape := teamDocuments[plansKey].shape
	c := PlanCable{ID: "c1", A: "a", B: "b", CableType: "OM4", CableID: "LY-1"}
	written, _ := json.Marshal(map[string]any{"p1": map[string]any{"plan": map[string]any{"cables": []PlanCable{c, {ID: "c2", A: "a", B: "b", CableID: "LY-2"}}}}})
	earlier := `{"p1":{"plan":{"cables":[{"a":"a","b":"b","id":"c1","media":"fibre"}]}}}`
	edits, err := shape.Diff(string(written), earlier)
	if err != nil {
		t.Fatal(err)
	}
	var kept []team.Edit
	for _, e := range edits {
		if !forgets(plansKey, e) {
			kept = append(kept, e)
		}
	}
	is, err := shape.Apply(string(written), kept)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"p1":{"plan":{"cables":[{"a":"a","b":"b","cableId":"LY-1","cableType":"OM4","id":"c1","media":"fibre"}]}}}`; is != want {
		t.Errorf("%s\nand not\n%s", is, want)
	}
	// This one takes them away by writing nothing in them.
	c.SayOf(CableNote{})
	raw, _ := json.Marshal(c)
	if !strings.Contains(string(raw), `"cableType":"","cableId":""`) {
		t.Errorf("nothing said is written %s", raw)
	}
}
