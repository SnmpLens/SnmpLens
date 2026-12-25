package app

import (
	"reflect"
	"testing"
)

// Two people who change the settings at once each keep what they did, and a
// target renamed stays in its place.
func TestTwoChangesAtOnceAreBothKept(t *testing.T) {
	was := `{"targets":"10.0.0.1 # one\n10.0.0.2\n10.0.0.3","targetOverrides":{"10.0.0.2":{"port":1161}},"targetGroups":[{"id":"default"}],"timeout":5}`
	alice := changeOf(was, `{"targets":"10.0.0.1 # core\n10.0.0.2\n10.0.0.3\n10.0.0.4","targetOverrides":{"10.0.0.2":{"port":1161},"10.0.0.4":{"port":162}},"targetGroups":[{"id":"default"}],"timeout":5}`)
	bob := changeOf(was, `{"targets":"10.0.0.1 # one\n//10.0.0.2","targetOverrides":{},"targetGroups":[{"id":"default"}],"timeout":9}`)
	want := object(`{"targets":"10.0.0.1 # core\n//10.0.0.2\n10.0.0.4","targetOverrides":{"10.0.0.4":{"port":162}},"targetGroups":[{"id":"default"}],"timeout":9}`)
	for _, order := range [][]docChange{{alice, bob}, {bob, alice}} {
		doc := was
		for _, c := range order {
			var err error
			if doc, err = c.on(doc); err != nil {
				t.Fatal(err)
			}
		}
		if got := object(doc); !reflect.DeepEqual(got, want) {
			t.Errorf("got %v\nwant %v", got, want)
		}
	}
	if c := changeOf(was, was); !c.nothing() {
		t.Errorf("nothing changed, and %+v is sent", c)
	}
	if doc, err := changeOf(``, was).on(``); err != nil || !reflect.DeepEqual(object(doc), object(was)) {
		t.Errorf("a first document: %v %v", doc, err)
	}
}
