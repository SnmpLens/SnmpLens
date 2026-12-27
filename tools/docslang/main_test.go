package main

import (
	"os"
	"path/filepath"
	"testing"

	"SnmpLens/pkg/guide"
)

// A part said to be up to date is shown, until its English says something else.
func TestAPartIsSettled(t *testing.T) {
	docs := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(docs, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(docs, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	title := func(id string) string {
		t.Helper()
		b, err := guide.Load(os.DirFS(docs), guide.Tongue{Code: "fr"})
		if err != nil {
			t.Fatal(err)
		}
		return b.Pages[0].Section(id).Title
	}
	write("documentation.html", `<section class="doc-group"><h2>One</h2><ul><li><a href="a.html">A</a><span>says</span></li></ul></section>`)
	write("a.html", `<div class="doc-body"><h1>A</h1><section id="x"><h2>Listening</h2><p>It listens.</p></section></div>`)
	write("fr/a.html", `<div class="doc-body"><h1>Le A</h1><section class="k" id="x"><h2>Écouter</h2><p>Il écoute.</p></section></div>`)
	if got := title("x"); got != "Listening" {
		t.Errorf("shown before it is settled: %q", got)
	}
	for range 2 { // said again, there is one mark
		if err := run(docs, "fr", []string{"a.html#x", "a.html"}); err != nil {
			t.Fatal(err)
		}
	}
	if x, a := title("x"), title(""); x != "Écouter" || a != "Le A" {
		t.Errorf("%q in %q", x, a)
	}
	write("a.html", `<div class="doc-body"><h1>A</h1><section id="x"><h2>Listening</h2><p>It listens on two ports.</p></section></div>`)
	if got := title("x"); got != "Listening" {
		t.Errorf("a late one is shown: %q", got)
	}
	for _, name := range []string{"a.html#y", "b.html"} {
		if err := run(docs, "fr", []string{name}); err == nil {
			t.Errorf("%s is settled, and is nowhere", name)
		}
	}
}
