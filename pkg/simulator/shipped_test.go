package simulator

import (
	"maps"
	"math"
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
				t.Parallel()
				const speed = 60
				p := pilotedModel(t, m.ID, time.Now(), func(d *Device) { d.Pilot.Speed = speed })
				l, began := p.l, p.now
				objs := slices.DeleteFunc(p.objs, func(o Object) bool {
					return o.Type == gosnmp.Counter32 || o.Type == gosnmp.Counter64 || o.NotifyOnly || timeGone.MatchString(o.OID)
				})
				read := func() []any { return readAll(objs, l, began, p.now) }
				rest := read()
				rows, seen := 1, 0
				if b.choose >= 0 {
					rows = l.shape.rows(b.choose)
				}
				if raceEnabled {
					rows = min(rows, 3)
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
					look := func() { differs = differs || !slices.Equal(rest, read()) }
					if err := l.start(b.id, row, p.now); err != nil {
						t.Fatal(err)
					}
					look()
					for _, c := range l.page(p.now).Changes {
						if c.Kind == ChangeValue && (c.Object == "" || strings.Contains(c.Object, "{")) {
							t.Errorf("row %d: %s changed, and has no name", row, c.OID)
						}
					}
					p.goes(full / speed)
					l.advance(p.now)
					look()
					if !differs && len(l.led) > 0 {
						// What is wrong with it shows in what follows, a while later.
						p.goes(15 * time.Minute / speed)
						look()
					}
					// A port that has no cable is one nobody can pull out.
					if differs {
						seen++
					}
					if err := l.stop(b.id, row, p.now); err != nil {
						t.Fatal(err)
					}
					if is := l.page(p.now); len(is.Runs) > 0 || is.Changed {
						t.Fatalf("row %d: something is left once it is stopped: %+v", row, is.Runs)
					}
					// What follows it goes back in its own time.
					p.goes(b.endOver/speed + time.Second)
					for n := 0; len(l.led) > 0 && !l.still; n++ {
						if p.goes(time.Second); n > 24*3600/speed {
							t.Fatal("in a day it does not settle")
						}
					}
					// What it settles at is worked out a step ahead.
					p.goes(2 * time.Second)
				}
				if seen == 0 {
					t.Error("a manager sees nothing of it, whatever row it is about")
				}
				runsOut := slices.ContainsFunc(m.live.controls, func(c control) bool { return c.follows != nil && c.follows.rate != nil })
				for i, is := range read() {
					if i < len(objs) && is != rest[i] {
						// What ran out was put back whole, and not where it was.
						if f, ok := objs[i].Value.(*formulaReading); ok && fills(l, f.f) {
							continue
						}
						t.Errorf("%s was %v and is %v", objs[i].OID, rest[i], is)
					} else if _, there := is.(bool); there && runsOut {
						// A line of its tables that says that something is low.
						continue
					} else if !alike(is, rest[i]) {
						t.Errorf("a counter's speed, or the ports: %v before and %v after", rest[i], is)
					}
				}
			})
		}
	}
}

// timeGone are the objects that move with the time whatever a device is set to: its clock,
// the time a processor gave each process, which is an Integer32, and for how long a server
// has been on.
var timeGone = regexp.MustCompile(`^\.?1\.3\.6\.1\.(2\.1\.25\.(1\.2\.0|5\.1\.1\.1\.\d+)|4\.1\.674\.10892\.5\.2\.5\.0)$`)

// readAll is what a manager reads of objs with the device as it is set at a time, then
// how fast each counter goes, which rows are there and which ports are up. What moves by itself is read as it was when they began.
// fills says that a formula is about something that fills up or runs out at a rate.
func fills(l *live, f *formula) bool {
	for i := range f.controls {
		if law := l.shape.m.controls[i].follows; law != nil && law.rate != nil {
			return true
		}
	}
	return false
}

// alike says that two readings are one, but for how a number is rounded.
func alike(a, b any) bool {
	x, ok := a.(float64)
	y, both := b.(float64)
	return a == b || ok && both && math.Abs(x-y) <= 1e-9*math.Abs(y)
}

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
	p := pilotedModel(t, m.ID(), noon, nil)
	p.l.send = func(name string, row Spot) []string { return []string{name + "/" + strconv.Itoa(row.Row)} }
	p.near("water", 7.6, 0.1)
	if err := p.l.start("pump-fails", 2, p.now); err != nil {
		t.Fatal(err)
	}
	if got := p.reads("1.3.6.1.4.1.32473.8.3.1.2.2"); got != int(3) {
		t.Errorf("the second pump is %v", got)
	}
	if got := p.reads("1.3.6.1.4.1.32473.8.1.0"); got != int(3) {
		t.Errorf("the chiller says %v of itself", got)
	}
	p.goes(10 * time.Minute)
	if got, _ := p.reads("1.3.6.1.4.1.32473.8.2.0").(int); got < 138 || got > 152 {
		t.Errorf("ten minutes later the water is at %v tenths", got)
	}
	if c := p.l.page(p.now).Changes; !slices.ContainsFunc(c, func(c Change) bool { return slices.Contains(c.Sent, "acmePumpFailed/2") }) {
		t.Errorf("what was sent: %+v", c)
	}
	// Water too warm for an hour has the compressor trip, until the pump is mended.
	p.goes(70 * time.Minute)
	p.near("compressor", 2, 0)
	if c := p.said(ChangeBreakdown, "The compressor trips"); c == nil || c.Why == nil || c.Why.Name != "Water" {
		t.Errorf("the compressor tripped because of %+v", c)
	}
	if err := p.l.stop("pump-fails", 2, p.now); err != nil {
		t.Fatal(err)
	}
	p.goes(3 * time.Hour)
	p.near("compressor", 1, 0)
	p.near("water", 7.6, 0.2)
}
