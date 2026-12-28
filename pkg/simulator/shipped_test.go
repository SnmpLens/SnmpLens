package simulator

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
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
			languages := []string{"fr", "de", "es", "zh"}
			// Its name is said in all of them or in none: many are a product's alone.
			said[f.Name] = slices.ContainsFunc(languages, func(l string) bool { return f.Translations[l][f.Name] != "" })
			for _, lang := range languages {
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
				objs, _, l, err := d.made()
				if err != nil {
					t.Fatal(err)
				}
				objs = slices.DeleteFunc(objs, func(o Object) bool {
					return o.Type == gosnmp.Counter32 || o.Type == gosnmp.Counter64 || o.NotifyOnly || timeGone.MatchString(o.OID)
				})
				now := time.Now()
				read := func(at time.Time) []any { return readAll(objs, l, now, at) }
				rest := read(now)
				rows, seen := 1, 0
				if b.choose >= 0 {
					rows = l.shape.rows(b.choose)
				}
				// Once its last step is done, or just before it ends by itself.
				var full time.Duration
				for _, s := range b.steps {
					full += s.after + s.over
				}
				if b.last > 0 {
					full = min(full, b.last-time.Second)
				}
				for row := 1; row <= rows; row++ {
					differs := false
					look := func() { differs = differs || !slices.Equal(rest, read(now)) }
					if err := l.start(b.id, row, now); err != nil {
						t.Fatal(err)
					}
					look()
					for _, c := range l.page(now).Changes {
						if c.Kind == ChangeValue && (c.Object == "" || strings.Contains(c.Object, "{")) {
							t.Errorf("row %d: %s changed, and has no name", row, c.OID)
						}
					}
					began := now
					for at, ok := l.due(now); ok && !at.After(began.Add(full)); at, ok = l.due(now) {
						now = at.Add(time.Millisecond)
						l.advance(now)
					}
					now = began.Add(full)
					l.advance(now)
					look()
					// A port that has no cable is one nobody can pull out.
					if differs {
						seen++
					}
					if err := l.stop(b.id, row, now); err != nil {
						t.Fatal(err)
					}
					if p := l.page(now); len(p.Runs) > 0 || p.Changed {
						t.Fatalf("row %d: something is left once it is stopped: %+v", row, p.Runs)
					}
					now = now.Add(b.endOver)
				}
				if seen == 0 {
					t.Error("a manager sees nothing of it, whatever row it is about")
				}
				for i, is := range read(now) {
					if i < len(objs) && is != rest[i] {
						t.Errorf("%s was %v and is %v", objs[i].OID, rest[i], is)
					} else if is != rest[i] {
						t.Errorf("a counter's speed, or the ports: %v before and %v after", rest[i], is)
					}
				}
			})
		}
	}
}

// timeGone are the objects that move with the time whatever a device is set to: its clock,
// and the time a processor gave each process, which is an Integer32.
var timeGone = regexp.MustCompile(`^\.?1\.3\.6\.1\.2\.1\.25\.(1\.2\.0|5\.1\.1\.1\.\d+)$`)

// readAll is what a manager reads of objs with the device as it is set at a time, then
// how fast each counter goes, which rows are there and which ports are up. What moves by itself is read as it was when they began.
func readAll(objs []Object, l *live, began, at time.Time) []any {
	v := l.state.Load().steady(at)
	out := make([]any, 0, len(objs)+len(l.shape.rates))
	for _, o := range objs {
		is := o.Value.read(clock{started: began, now: began, live: v})
		if b, ok := is.([]byte); ok {
			is = string(b)
		}
		out = append(out, is)
	}
	for _, r := range l.shape.rates {
		out = append(out, r.rate(v))
	}
	// Its tables are made again from these.
	for _, there := range l.shape.m.there(v) {
		out = append(out, there)
	}
	if b := l.shape.m.box; b != nil {
		out = append(out, string(b.links(v)))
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
	l.send = func(name string, row Spot) []string { return []string{name + "/" + strconv.Itoa(row.Row)} }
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
