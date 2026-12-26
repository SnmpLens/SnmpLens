package team

import (
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"testing"
)

type person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Pass string `json:"pass"`
}

type inner struct {
	User string            `json:"user"`
	Port int               `json:"port"`
	To   []string          `json:"to,omitempty"`
	Of   map[string]string `json:"of,omitempty"`
}

type form struct {
	Name    string            `json:"name"`
	On      bool              `json:"on"`
	To      []string          `json:"to"`
	More    []string          `json:"more,omitempty"`
	People  []person          `json:"people"`
	Of      map[string]string `json:"of"`
	Own     *inner            `json:"own"`
	Omitted inner             `json:"omitted,omitzero"`
	Numbers []int             `json:"numbers"`
}

// Whatever a form becomes, what was changed of it gives it back.
func TestAFormIsWhatWasChangedOfIt(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	word := func() string { return []string{"", "a", "b", "c", "d"}[r.IntN(5)] }
	words := func() (out []string) {
		for range r.IntN(4) {
			out = append(out, word())
		}
		return out
	}
	names := func() map[string]string {
		if r.IntN(3) == 0 {
			return nil
		}
		out := map[string]string{}
		for range r.IntN(3) {
			out[word()] = word()
		}
		return out
	}
	some := func() inner { return inner{User: word(), Port: r.IntN(3), To: words(), Of: names()} }
	any := func() form {
		f := form{Name: word(), On: r.IntN(2) == 0, To: words(), More: words(), Of: names()}
		for range r.IntN(4) {
			f.People = append(f.People, person{word(), word(), word()})
		}
		for range r.IntN(3) {
			f.Numbers = append(f.Numbers, r.IntN(3))
		}
		if r.IntN(2) == 0 {
			own := some()
			f.Own = &own
		}
		if r.IntN(2) == 0 {
			f.Omitted = some()
		}
		return f
	}
	written := func(f form) string {
		raw, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for range 5000 {
		was, is := any(), any()
		changes, err := Changes(was, is)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := With(was, changes); err != nil || written(got) != written(is) {
			t.Fatalf("\nwas %s\nis  %s\ngot %s\nby  %v, %v", written(was), written(is), written(got), changes, err)
		}
	}
}

// A form is saved to what there is by then: two people who had it open at once each
// have what they changed, and neither what the other did.
func TestTwoFormsSavedAtOnce(t *testing.T) {
	was := form{Name: "one", On: true, People: []person{{"a", "Ann", "x"}, {"b", "Bea", "y"}}, Numbers: []int{1, 2}}
	alice, bob := was, was
	alice.Name, alice.To, alice.More = "hers", []string{"alice@x"}, []string{"m1"}
	alice.People = []person{{"a", "Ann", "her pass"}, {"b", "Bea", "y"}, {"c", "Cat", "z"}}
	alice.Of, alice.Omitted.User = map[string]string{"t1": "a"}, "hers"
	bob.On, bob.To, bob.More = false, []string{"bob@x"}, []string{"m2"}
	bob.People = []person{{"a", "Ann", "x"}, {"d", "Dan", "w"}} // Bea is gone, Dan is there
	bob.Of, bob.Own, bob.Omitted.Port, bob.Numbers = map[string]string{"t2": "b"}, &inner{User: "his", Port: 7}, 9, []int{3}

	is := was
	for _, did := range []form{alice, bob} {
		changes, err := Changes(was, did)
		if err == nil {
			is, err = With(is, changes)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	want := form{Name: "hers", On: false, To: []string{"alice@x", "bob@x"}, More: []string{"m1", "m2"},
		People: []person{{"a", "Ann", "her pass"}, {"c", "Cat", "z"}, {"d", "Dan", "w"}},
		Of:     map[string]string{"t1": "a", "t2": "b"}, Own: &inner{User: "his", Port: 7}, Omitted: inner{User: "hers", Port: 9}, Numbers: []int{3}}
	if !reflect.DeepEqual(is, want) {
		t.Errorf("it is\n %+v\nand not\n %+v", is, want)
	}
	if changes, err := Changes(was, was); err != nil || len(changes) != 0 {
		t.Errorf("nothing changed is %v, %v", changes, err)
	}
	if _, err := With(was, []Edit{{Path: []Step{{Field: "on"}}, Value: json.RawMessage(`"maybe"`)}}); err == nil {
		t.Error("what the form cannot hold was taken")
	}
	// What is changed of the form does not reach what it was made from.
	if was.People[0].Pass != "x" || len(was.To) != 0 {
		t.Errorf("what it was made from moved: %+v", was)
	}
}

// What is one thing changes whole.
func TestAPartThatIsOneThingChangesWhole(t *testing.T) {
	was := form{Omitted: inner{User: "run", To: []string{"--to", "a"}}}
	alice, bob := was, was
	alice.Omitted, bob.Omitted = inner{User: "run", To: []string{"--to", "b"}}, inner{User: "run", To: []string{"--to", "c"}}
	is := was
	for _, did := range []form{alice, bob} {
		changes, err := Changes(was, did, "omitted")
		if err != nil || len(changes) != 1 {
			t.Fatal(changes, err)
		}
		if is, err = With(is, changes); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(is, bob) {
		t.Errorf("it is %+v", is)
	}
}
