package app

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var updateBound = flag.Bool("update-bound", false, "rewrite testdata/bound.txt from App's method set")

// Every exported method of App is a function the renderer can call — Wails
// binds the whole method set, promoted methods included — so the set is held
// to a list, and a method that appears or changes is one somebody meant.
//
// The list is what made it safe to take the window out of this package: the
// lifecycle and the window's own calls moved to internal/webview and to a
// Lifecycle the renderer cannot reach, and the methods the renderer calls
// stayed what they were, signature for signature. A method added on purpose is
// added to the list with -update-bound.
func TestTheRendererCallsWhatIsListed(t *testing.T) {
	typ := reflect.TypeOf(&App{})
	var lines []string
	for i := 0; i < typ.NumMethod(); i++ {
		m := typ.Method(i)
		lines = append(lines, m.Name+signature(m.Type))
	}
	got := strings.Join(lines, "\n") + "\n"

	path := filepath.Join("testdata", "bound.txt")
	if *updateBound {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout may have turned the line ends into CRLF.
	want := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if got == want {
		return
	}
	wantSet := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(want), "\n") {
		wantSet[l] = true
	}
	for _, l := range lines {
		if !wantSet[l] {
			t.Errorf("the renderer can call a method not listed: %s", l)
		}
		delete(wantSet, l)
	}
	for l := range wantSet {
		t.Errorf("a listed method is gone or changed: %s", l)
	}
}

// signature writes a method's parameters and results, the receiver left out.
func signature(f reflect.Type) string {
	var in, out []string
	for i := 1; i < f.NumIn(); i++ {
		in = append(in, f.In(i).String())
	}
	if f.IsVariadic() {
		in[len(in)-1] = "..." + strings.TrimPrefix(in[len(in)-1], "[]")
	}
	for i := 0; i < f.NumOut(); i++ {
		out = append(out, f.Out(i).String())
	}
	s := "(" + strings.Join(in, ", ") + ")"
	switch len(out) {
	case 0:
	case 1:
		s += " " + out[0]
	default:
		s += " (" + strings.Join(out, ", ") + ")"
	}
	return s
}
