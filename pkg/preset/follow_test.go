package preset

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/calc"
)

// aDevice answers what a preset asks: some rows for each column that is walked, and of what
// may be read several ways, those it was drawn to have.
func aDevice(p Preset, r *rand.Rand) (columns map[string][]Instance, answered func(string) bool) {
	columns = map[string][]Instance{}
	for _, column := range DiscoveryWalks(p) {
		for i := range r.IntN(6) {
			columns[column] = append(columns[column], Instance{Suffix: fmt.Sprint(i*3 + 1), Label: fmt.Sprintf("row %d", i*3+1)})
		}
	}
	for _, w := range p.Widgets {
		if d := w.Discover; d != nil && d.Where != nil {
			kept := append(slices.Clone(d.Where.Is), "nothing")
			where := columns[normaliseOID(d.Where.Column)]
			for i := range where {
				where[i].Label = kept[r.IntN(len(kept))]
			}
		}
	}
	seed := r.Uint64()
	return columns, func(oid string) bool {
		n := seed
		for _, c := range []byte(oid[:strings.LastIndexByte(oid, '.')]) {
			n = n*31 + uint64(c)
		}
		return n%3 != 0
	}
}

func boundTo(p Preset, columns map[string][]Instance, answered func(string) bool) (Preset, []calc.Value) {
	return Materialise(Choose(Expand(p, Found(p, columns)), answered))
}

func inJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

// What a device was bound with is enough to bind it again, whatever of it the model reads and
// whatever the device has: nothing is asked, and nothing comes out otherwise.
func TestADeviceIsBoundAgainByWhatItHad(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "presets", "*.json"))
	if len(files) < 20 {
		t.Fatalf("%d presets", len(files))
	}
	for _, file := range files {
		p, errs, err := LoadFile(file)
		if err != nil || len(errs) > 0 {
			t.Fatal(file, err, errs)
		}
		for seed := range uint64(40) {
			columns, answered := aDevice(p, rand.New(rand.NewPCG(seed, 1)))
			bound, values := boundTo(p, columns, answered)
			// As a session keeps it: through JSON, where a value's key is all there is.
			var kept []Widget
			if err := json.Unmarshal([]byte(inJSON(bound.Widgets)), &kept); err != nil {
				t.Fatal(err)
			}
			again, ok := Again(p, kept, values, Lacking(p, kept))
			if !ok {
				t.Fatalf("%s, device %d: something would be asked", filepath.Base(file), seed)
			}
			is, computed := Materialise(again)
			if inJSON(is.Widgets) != inJSON(bound.Widgets) || inJSON(computed) != inJSON(values) {
				t.Fatalf("%s, device %d:\n%s\nnot\n%s", filepath.Base(file), seed, inJSON(is.Widgets), inJSON(bound.Widgets))
			}
		}
	}
}

// What is asked again is what was never asked: other rows, more of them than there was room
// for, or another way of reading a figure the device had in none.
func TestWhatWasNeverAskedIsAsked(t *testing.T) {
	const octets, name, kind = "1.3.6.1.2.1.2.2.1.10", "1.3.6.1.2.1.31.1.1.1.1", "1.3.6.1.2.1.2.2.1.3"
	load := func(oid string) Widget {
		return Widget{Kind: KindValue, Title: "Load", Variant: "cpu", OIDs: []string{oid}}
	}
	model := func() Preset {
		return Preset{FormatVersion: 3, Name: "m", IntervalSec: 60, Widgets: []Widget{
			{Kind: KindChart, Title: "Traffic", OIDs: []string{octets + ".{#}"}, Discover: &Discover{Walk: name}},
			load("1.3.6.1.4.1.9.1.0"), load("1.3.6.1.4.1.9.2.0"),
		}}
	}
	rows := func(n int) (out []Instance) {
		for i := range n {
			out = append(out, Instance{Suffix: fmt.Sprint(i + 1), Label: "p"})
		}
		return out
	}
	for _, c := range []struct {
		what   string
		rows   int
		has    string
		change func(p *Preset)
		asked  bool
	}{
		{"nothing", 3, "9.2.0", func(*Preset) {}, false},
		{"a limit", 3, "9.2.0", func(p *Preset) { p.Widgets[0].Threshold = &Threshold{Max: new(float64)} }, false},
		{"another object of the same rows", 3, "9.2.0", func(p *Preset) { p.Widgets[0].OIDs = []string{"1.3.6.1.2.1.2.2.1.16.{#}"} }, false},
		{"other rows", 3, "9.2.0", func(p *Preset) { p.Widgets[0].Discover.Walk = kind }, true},
		{"some rows of them", 3, "9.2.0", func(p *Preset) { p.Widgets[0].Discover.Where = &Where{Column: kind, Is: []string{"6"}} }, true},
		{"a kind with more room", 3, "9.2.0", func(p *Preset) { p.Widgets[0].Kind = KindGrid }, false},
		{"a kind with more room, for more rows than were kept", 20, "9.2.0", func(p *Preset) { p.Widgets[0].Kind = KindGrid }, true},
		{"another way first", 3, "9.2.0", func(p *Preset) { p.Widgets[1] = load("1.3.6.1.4.1.9.3.0") }, false},
		{"the way it had, gone", 3, "9.2.0", func(p *Preset) { p.Widgets[2] = load("1.3.6.1.4.1.9.3.0") }, true},
		{"no way, as before", 3, "none", func(p *Preset) { p.Widgets[1].Title = "CPU" }, false},
		{"another way, of what it had in none", 3, "none", func(p *Preset) { p.Widgets[1] = load("1.3.6.1.4.1.9.3.0") }, true},
		{"one more thing", 3, "9.2.0", func(p *Preset) {
			p.Widgets = append(p.Widgets, Widget{Kind: KindValue, OIDs: []string{"1.3.6.1.2.1.1.3.0"}})
		}, false},
	} {
		was := model()
		bound, values := boundTo(was, map[string][]Instance{name: rows(c.rows)}, func(oid string) bool { return strings.HasSuffix(oid, c.has) })
		is := model()
		c.change(&is)
		if _, ok := Again(is, bound.Widgets, values, Lacking(was, bound.Widgets)); ok == c.asked {
			t.Errorf("%s: asked %v", c.what, !ok)
		}
	}
}

// A dashboard somebody arranged keeps its drawing: it takes the limits, and what is new,
// under the rest; what they took out of it stays out.
func TestAnArrangedDashboardFollowsItsModel(t *testing.T) {
	value := func(title, oid string, y int, limit float64) Widget {
		w := Widget{Kind: KindValue, Title: title, OIDs: []string{oid}, Layout: &Layout{X: 0, Y: y, W: 4, H: 1}}
		if limit > 0 {
			w.Threshold = &Threshold{Max: &limit}
		}
		return w
	}
	was := Preset{Widgets: []Widget{value("a", "1.1", 0, 90), value("b", "1.2", 1, 0), value("c", "1.3", 2, 0)}}
	is := Preset{Widgets: []Widget{value("a", "1.1", 0, 80), value("b", "1.2", 1, 0), value("c", "1.4", 2, 0), value("d", "1.5", 3, 0), value("e", "1.6", 4, 0)}}
	// b was taken out, a was made large and put lower, and something of theirs was added.
	theirs := value("uptime", "1.9", 6, 0)
	large := value("mine", "1.1", 4, 90)
	large.Layout.W, large.View = 12, &View{Size: "large"}
	arranged := []Widget{theirs, large, was.Widgets[2]}
	digests := func(p Preset) (out []string) {
		for _, w := range p.Widgets {
			out = append(out, Digest(w))
		}
		return out
	}
	got := Adopt(arranged, is.Widgets, digests(is), Digests(was), nil)
	said := func(widgets []Widget) string {
		var out []string
		for _, w := range widgets {
			limit := ""
			if w.Threshold != nil {
				limit = fmt.Sprintf(" <%v", *w.Threshold.Max)
			}
			out = append(out, fmt.Sprintf("%s %s@%d+%d%s", w.Title, w.OIDs[0], w.Layout.Y, w.Layout.W, limit))
		}
		return strings.Join(out, ", ")
	}
	if want := "uptime 1.9@6+4, mine 1.1@4+12 <80, c 1.4@2+4, d 1.5@7+4, e 1.6@8+4"; said(got) != want {
		t.Errorf("%s\nnot %s", said(got), want)
	}
	if *arranged[1].Threshold.Max != 90 {
		t.Error("what it was made from has changed")
	}
	// Of one from before the models, what was taken out is not known: nothing is added.
	if got := Adopt(arranged, is.Widgets, digests(is), nil, nil); len(got) != 3 {
		t.Errorf("added to one that says nothing of its model: %s", said(got))
	}
	// A limit given on the dashboard is this device's own.
	if got := Adopt(arranged, is.Widgets, digests(is), nil, func(reading string) bool { return reading == "1.1" }); *got[1].Threshold.Max != 90 {
		t.Errorf("its own limit was written over: %s", said(got))
	}
}

// What changes of a device is said once however many widgets it is in, and a limit first.
func TestChangesAreSaidOnce(t *testing.T) {
	at := func(max float64) *Threshold { return &Threshold{Max: &max} }
	was := []Widget{
		{Kind: KindGrid, Title: "Ports", OIDs: []string{"1.1", "1.2"}},
		{Kind: KindChart, Title: "Use", OIDs: []string{"2.1"}, Threshold: at(90)},
		{Kind: KindChart, Title: "Use", OIDs: []string{"2.2"}, Threshold: at(90)},
		{Kind: KindTable, Title: "Fans", Columns: []Column{{Name: "Speed", OID: "3.{#}"}, {Name: "State", OID: "4.{#}"}}, Rows: []Instance{{Suffix: "1"}}},
		{Kind: KindValue, Title: "Load", OIDs: []string{"5.0"}},
		{Kind: KindText, Title: "Read me"},
	}
	if got := Changes(was, was); len(got) != 0 {
		t.Errorf("nothing changed: %+v", got)
	}
	is := []Widget{
		{Kind: KindValue, Title: "Uptime", OIDs: []string{"6.0"}},
		{Kind: KindGrid, Title: "Ports", OIDs: []string{"1.1", "1.2", "1.3"}},
		{Kind: KindChart, Title: "Use", OIDs: []string{"2.1"}, Threshold: at(80)},
		{Kind: KindChart, Title: "Use", OIDs: []string{"2.2"}, Threshold: at(80)},
		{Kind: KindTable, Title: "Fans", Columns: []Column{{Name: "Speed", OID: "3.{#}", Threshold: at(5)}, {Name: "State", OID: "4.{#}"}}, Rows: []Instance{{Suffix: "1"}}},
		{Kind: KindValue, Title: "Processor", OIDs: []string{"5.0"}},
	}
	got := Changes(was, is)
	want := []Change{
		{Title: "Use", Was: at(90), Is: at(80)}, {Title: "Fans", Column: "Speed", Is: at(5)},
		{Title: "Ports", What: ChangedReading}, {Title: "Processor", What: ChangedDrawing},
		{Title: "Uptime", What: WidgetAdded}, {Title: "Read me", What: WidgetGone},
	}
	if inJSON(got) != inJSON(want) {
		t.Errorf("got  %s\nwant %s", inJSON(got), inJSON(want))
	}
}
