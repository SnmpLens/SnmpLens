package simulator

import (
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Every device that is a file reads, and says all it says in the four other
// languages: a text left out would be the one English one on its page.
func TestTheShippedFilesReadAndAreTranslated(t *testing.T) {
	for _, m := range shipped() {
		t.Run(m.ID, func(t *testing.T) {
			raw, ok := ShippedModel(m.ID)
			if !ok {
				t.Fatalf("devices/%s.json is not the file of the model it declares", m.ID)
			}
			f, err := decodeModel(raw)
			if err != nil {
				t.Fatal(err)
			}
			said := map[string]bool{f.Description: true}
			states := func(l orderedStates, shown bool) {
				for _, s := range l {
					said[s.Name] = said[s.Name] || shown
				}
			}
			for _, p := range f.Parameters {
				said[p.Name] = true
			}
			for _, c := range f.Controls {
				said[c.Name], said[c.Group] = true, true
				states(c.States, true)
			}
			for _, c := range f.Computed {
				said[c.Name], said[c.Group] = true, true
				states(c.States, c.Name != "")
			}
			for _, b := range f.Breakdowns {
				said[b.Name], said[b.Note] = true, true
			}
			for _, p := range f.Parts {
				said[p.Name] = true
			}
			delete(said, "")
			for _, lang := range []string{"fr", "de", "es", "zh"} {
				for _, text := range slices.Sorted(maps.Keys(said)) {
					if said[text] && f.Translations[lang][text] == "" {
						t.Errorf("%s does not say %q", lang, text)
					}
				}
				for text := range f.Translations[lang] {
					if _, ok := said[text]; !ok {
						t.Errorf("%s translates %q, which the file does not say", lang, text)
					}
				}
			}
		})
	}
}

// What a file says answers to every breakdown it has: each does something a
// manager can read, whatever row it is about, and stopping it puts all back.
func TestEveryShippedBreakdownIsSeenAndEnds(t *testing.T) {
	for _, m := range shipped() {
		for i := range m.live.breakdowns {
			b := &m.live.breakdowns[i]
			t.Run(m.ID+"/"+b.id, func(t *testing.T) {
				d := Device{ID: "d", Name: "sim-01", Model: m.ID}
				_, _, l, err := d.made()
				if err != nil {
					t.Fatal(err)
				}
				now := time.Now()
				rest := readAll(t, d, l, now)
				rows := 1
				if b.choose >= 0 {
					rows = l.shape.rows(b.choose)
				}
				for row := 1; row <= rows; row++ {
					if err := l.start(b.id, row, now); err != nil {
						t.Fatal(err)
					}
					changes := l.page(now).Changes
					if !slices.ContainsFunc(changes, func(c Change) bool { return c.Kind == ChangeValue }) {
						t.Fatalf("row %d: no value changed: %+v", row, changes)
					}
					for _, c := range changes {
						if c.Kind == ChangeValue && (c.Object == "" || strings.Contains(c.Object, "{")) {
							t.Errorf("row %d: %s changed, and has no name", row, c.OID)
						}
					}
					if err := l.stop(b.id, row, now); err != nil {
						t.Fatal(err)
					}
					if p := l.page(now); len(p.Runs) > 0 || p.Changed {
						t.Fatalf("row %d: something is left once it is stopped: %+v", row, p.Runs)
					}
				}
				after := now.Add(b.endOver)
				for oid, was := range rest {
					if is := readAll(t, d, l, after)[oid]; is != was {
						t.Errorf("%s was %v and is %v", oid, was, is)
					}
				}
			})
		}
	}
}

// readAll is every value of d that follows what it is set to, less what swings.
func readAll(t *testing.T, d Device, l *live, at time.Time) map[string]string {
	t.Helper()
	out := map[string]string{}
	v := l.state.Load().steady(at)
	for _, r := range l.measured {
		out[r.oid] = r.text(v)
	}
	for _, w := range l.watch {
		if w.r != nil {
			out[w.r.oid] = w.r.text(v)
		}
	}
	return out
}

// The example of the documentation is a file that is read, that does what the page says
// of it, and that is the one printed there.
func TestTheExampleThatBreaksDownIsTheOneOfTheDocumentation(t *testing.T) {
	raw, err := os.ReadFile("testdata/custom-model-live.json")
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile("../../docs/snmp-simulator.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ReplaceAll(string(page), "\r\n", "\n"), "<pre><code>"+strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n"))+"</code></pre>") {
		t.Error("docs/snmp-simulator.html prints another file")
	}
	m, err := ParseCustomModel(raw)
	if err != nil {
		t.Fatal(err)
	}
	useCustomModels(t, m)
	t0 := time.Now()
	l, tr := benchLive(t, Device{ID: "chiller", Name: "chiller", Model: m.ID(), Address: "127.0.0.1", Versions: []string{"v2c"}, Community: "public"}, t0)
	l.send = func(name string, row int) []string { return []string{name + "/" + strconv.Itoa(row)} }
	if err := l.start("pump-fails", 2, t0); err != nil {
		t.Fatal(err)
	}
	at := func(oid string, after time.Duration) any {
		id, err := parseOID(oid)
		if err != nil {
			t.Fatal(err)
		}
		now := t0.Add(after)
		e := tr.get(id)
		if e == nil {
			t.Fatalf("%s is not answered", oid)
		}
		return e.val.read(clock{started: t0, now: now, live: l.state.Load().view(now)})
	}
	if got := at("1.3.6.1.4.1.32473.8.3.1.2.2", 0); got != int(3) {
		t.Errorf("the second pump is %v", got)
	}
	if got := at("1.3.6.1.4.1.32473.8.1.0", 0); got != int(3) {
		t.Errorf("the chiller says %v of itself", got)
	}
	if got, _ := at("1.3.6.1.4.1.32473.8.2.0", 10*time.Minute).(int); got < 140 || got > 160 {
		t.Errorf("ten minutes later the water is at %v tenths", got)
	}
	if c := l.page(t0).Changes; !slices.ContainsFunc(c, func(c Change) bool { return slices.Contains(c.Sent, "acmePumpFailed/2") }) {
		t.Errorf("what was sent: %+v", c)
	}
}
