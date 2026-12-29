package native

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/preset"
)

// The examples of before the models, whose titles are left in the words of their files.
var examples = []string{"cisco-generic.json", "disk-space.json", "host-resources.json", "interfaces.json", "port-traffic.json",
	"switch-drawing.json", "switch-ports.json", "widget-tour.json"}

// asWritten are the states of a protocol, which are its own words in every language.
var asWritten = []string{"established", "open sent", "open confirm", "connect", "attempt", "init", "two-way", "exchange", "exchange start", "full",
	"NTP", "25 ns", "100 ns", "250 ns", "1 µs", "2.5 µs", "10 µs", "25 µs", "100 µs", "250 µs", "1 ms", "2.5 ms", "10 ms", "25 ms", "100 ms", "250 ms", "1 s", "10 s"}

// Every word of the models SnmpLens brings has its translation, and every word translated
// is one of theirs: a title changed in a file would otherwise be shown in English, and
// nothing would say so.
func TestTheModelsAreSaidInTheWindowsLanguage(t *testing.T) {
	dir := filepath.Join("..", "..", "presets")
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	said := map[string]string{}
	for _, f := range files {
		m, ours := modelNames[f.Name()]
		if ours == slices.Contains(examples, f.Name()) {
			t.Errorf("%s is neither a model nor an example, or both", f.Name())
		}
		p, errs, err := preset.LoadFile(filepath.Join(dir, f.Name()))
		if err != nil || len(errs) > 0 {
			t.Fatal(f.Name(), err, errs)
		}
		if !ours {
			// Those called by a MIB alone are called so in every language.
			if m = exampleNames[f.Name()]; m.name != p.Name && !strings.HasSuffix(p.Name, " (IF-MIB)") {
				t.Errorf("%s is called %q, and %q in the window", f.Name(), p.Name, m.name)
			}
			continue
		}
		if p.Name != m.name {
			t.Errorf("%s is called %q, and %q in the window", f.Name(), p.Name, m.name)
		}
		for _, w := range p.Widgets {
			words := append(slices.Collect(maps.Values(w.Labels)), w.Title)
			for _, c := range w.Calcs {
				words = append(words, c.Name)
			}
			for _, c := range w.Columns {
				words = append(append(words, c.Name), slices.Collect(maps.Values(c.Labels))...)
			}
			words = append(words, slices.Collect(maps.Values(w.OIDLabels))...)
			for _, word := range words {
				said[word] = f.Name()
			}
		}
	}
	for word, file := range said {
		if word != "" && modelWords[word] == "" && !slices.Contains(asWritten, word) {
			t.Errorf("%s: %q is translated nowhere", file, word)
		}
	}
	for word := range modelWords {
		if said[word] == "" {
			t.Errorf("no model says %q any more", word)
		}
	}
	for _, word := range asWritten {
		if said[word] == "" {
			t.Errorf("no model says %q any more, which is left as written", word)
		}
	}
}
