package native

import (
	"fmt"
	"slices"
	"testing"

	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
)

// The history as the History tab asks it, over what the operations left.

func (f *fakeOps) DeleteHistoryEntry(id string) error {
	return f.DeleteHistoryEntries([]string{id})
}

func (f *fakeOps) DeleteHistoryEntries(ids []string) error {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	if f.keeps != nil {
		return f.keeps
	}
	f.history = slices.DeleteFunc(f.history, func(e map[string]any) bool { id, _ := e["id"].(string); return slices.Contains(ids, id) })
	return nil
}

func (f *fakeOps) ClearHistory() error {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	if f.keeps != nil {
		return f.keeps
	}
	f.history = nil
	return nil
}

func (f *fakeOps) historySize() int {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	return len(f.history)
}

// keep writes entries into the history as JSON reads them back, newest
// first.
func (f *fakeOps) keep(entries ...map[string]any) {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	f.history = append(f.history, entries...)
}

// walkEntry is a walk kept in the history, its varbinds as JSON reads them.
func walkEntry(id, ts string, values map[string]any) map[string]any {
	var vbs []any
	for _, oid := range []string{".1.3.6.1.2.1.2.2.1.10.1", ".1.3.6.1.2.1.2.2.1.10.2", ".1.3.6.1.2.1.2.2.1.10.10"} {
		if v, ok := values[oid]; ok {
			vbs = append(vbs, map[string]any{"oid": oid, "type": "Counter32", "value": v})
		}
	}
	return map[string]any{"id": id, "operation": "WALK", "oid": "1.3.6.1.2.1.2.2.1.10", "targets": []any{"127.0.0.1"},
		"version": "v2c", "success": true, "duration": 40.0, "timestamp": ts, "totalResults": float64(len(vbs)),
		"results": []any{map[string]any{"target": "127.0.0.1", "result": map[string]any{
			"oid": "1.3.6.1.2.1.2.2.1.10", "type": "WalkResponse", "value": vbs}}}}
}

// openHistory opens the History tab and waits for what it reads.
func openHistory(s *shell, n int) *historyPage {
	p := &s.u.history
	s.u.tab.Selected = indexOf(tabHistory)
	s.settle("the history", func() bool { return !p.loading && len(p.entries) == n })
	return p
}

func (p *historyPage) entry(id string) *histEntry {
	for _, e := range p.entries {
		if e.id == id {
			return e
		}
	}
	return nil
}

func ids(es []*histEntry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.id)
	}
	return out
}

// What is refused, by a server that is away, is back where it was, and is not said to be
// done.
func TestAnEntryThatIsNotDeletedIsListedAgain(t *testing.T) {
	s := newShell(t, 1400)
	all := []string{"a", "b", "c", "d"}
	for i, id := range all {
		s.app.keep(walkEntry(id, fmt.Sprintf("2026-12-15T09:%02d:00.000Z", 50-i), nil))
	}
	p := openHistory(s, len(all))
	s.app.opsMu.Lock()
	s.app.keeps = team.Away
	s.app.opsMu.Unlock()
	for what, do := range map[string]func(){
		"one": func() { s.push(&p.entry("b").del) },
		"some": func() {
			p.selected = map[string]bool{"a": true, "c": true}
			p.selectMode = true
			s.push(&p.deleteSel)
		},
		"all": func() {
			s.push(&p.clearBtn)
			s.push(&p.clearYes)
		},
	} {
		from := len(s.said)
		do()
		s.settle(what, func() bool { return len(s.said) > from && slices.Equal(ids(p.entries), all) })
		if said := s.said[from:]; !slices.Equal(said, []string{"The server cannot be reached"}) {
			t.Errorf("%s: said %q", what, said)
		}
	}
	s.app.opsMu.Lock()
	s.app.keeps = nil
	s.app.opsMu.Unlock()
	from := len(s.said)
	s.push(&p.entry("b").del)
	s.settle("deleted", func() bool { return len(s.said) > from })
	if said := s.said[from:]; s.app.historySize() != 3 || !slices.Equal(said, []string{"Entry removed from history."}) {
		t.Errorf("said %q", said)
	}
}

func TestTheHistoryIsListedFilteredAndSorted(t *testing.T) {
	s := newShell(t, 1400)
	s.app.keep(
		map[string]any{"id": "get", "operation": "GET", "oid": "1.3.6.1.2.1.1.3.0", "targets": []any{"10.0.0.2"},
			"success": true, "duration": 1500.0, "timestamp": "2026-12-15T09:30:05.000Z",
			"results": []any{map[string]any{"target": "10.0.0.2", "result": map[string]any{"oid": "1.3.6.1.2.1.1.3.0", "type": "TimeTicks", "value": 8640123.0}}}},
		map[string]any{"id": "set", "operation": "SET", "oid": "1.3.6.1.2.1.1.5.0", "targets": []any{"10.0.0.1"},
			"success": false, "error": "noAccess", "duration": 3.0, "timestamp": "2026-12-15T09:20:00.000Z", "value": "x", "valueType": "OctetString"},
		walkEntry("walk", "2026-12-15T09:10:00.000Z", map[string]any{".1.3.6.1.2.1.2.2.1.10.1": 5.0}),
	)
	p := openHistory(s, 3)
	if got := ids(p.filtered()); !slices.Equal(got, []string{"get", "set", "walk"}) {
		t.Errorf("newest first: %v", got)
	}
	get, set, walk := p.entry("get"), p.entry("set"), p.entry("walk")
	if v, state, _ := s.u.valueBadge(get); v != "1d 0h 0m 1s (8,640,123)" || state != kit.StateValue {
		t.Errorf("a GET's badge: %q %v", v, state)
	}
	if v, _, tip := s.u.valueBadge(set); v != "Error" || tip != "noAccess" {
		t.Errorf("a failed SET's badge: %q %q", v, tip)
	}
	if v, _, _ := s.u.valueBadge(walk); v != "1 result" {
		t.Errorf("a walk's badge: %q", v)
	}
	if durationText(get.duration) != "1.50s" || durationText(set.duration) != "3ms" {
		t.Errorf("durations %q %q", durationText(get.duration), durationText(set.duration))
	}

	p.search.SetText("noacc")
	if got := ids(p.filtered()); !slices.Equal(got, []string{"set"}) {
		t.Errorf("searched for an error: %v", got)
	}
	p.search.SetText("10.0.0.2")
	if got := ids(p.filtered()); !slices.Equal(got, []string{"get"}) {
		t.Errorf("searched for a target: %v", got)
	}
	p.search.SetText("")
	p.opSel.Selected = 5 // WALK
	if got := ids(p.filtered()); !slices.Equal(got, []string{"walk"}) {
		t.Errorf("the walks: %v", got)
	}
	p.opSel.Selected, p.statusSel.Selected = 0, 2
	if got := ids(p.filtered()); !slices.Equal(got, []string{"set"}) {
		t.Errorf("the failures: %v", got)
	}
	p.statusSel.Selected = 0
	s.frame()

	// By duration, the shortest first; again, the longest.
	s.push(&p.sorts[3])
	if got := ids(p.filtered()); !slices.Equal(got, []string{"set", "walk", "get"}) {
		t.Errorf("by duration: %v", got)
	}
	s.push(&p.sorts[3])
	if got := ids(p.filtered()); !slices.Equal(got, []string{"get", "walk", "set"}) {
		t.Errorf("by duration, again: %v", got)
	}
	// By status, a failure first.
	s.push(&p.sorts[4])
	if got := p.filtered(); got[0].id != "set" {
		t.Errorf("by status: %v", ids(got))
	}

	// Twenty an page.
	for i := range 25 {
		s.app.keep(map[string]any{"id": fmt.Sprint("old", i), "operation": "GET", "oid": "1.3", "success": true,
			"timestamp": fmt.Sprintf("2026-12-14T10:%02d:00.000Z", i)})
	}
	p.sortKey, p.sortAsc = "", false
	s.u.tab.Selected = indexOf(tabOperations)
	s.frame()
	p = openHistory(s, 28)
	if pages(len(p.filtered())) != 2 || p.page != 0 {
		t.Fatalf("%d pages, on %d", pages(len(p.filtered())), p.page)
	}
	s.push(&p.next)
	if p.page != 1 {
		t.Errorf("page %d", p.page)
	}
	s.push(&p.prev)
	if p.page != 0 {
		t.Errorf("back to page %d", p.page)
	}
}

func TestAnEntryOpensOnWhatCameBack(t *testing.T) {
	s := newShell(t, 1400)
	o := &s.u.ops
	o.tab.Selected = opWalk
	o.oid[opWalk].SetText("1.3.6.1.2.1.2")
	s.frame()
	s.u.runOperation(opWalk, "v2c")
	s.settle("the walk", func() bool { return o.shown != nil })
	p := openHistory(s, 1)
	e := p.entries[0]
	if e.op != "WALK" || e.total != 3 || len(e.targets) != 2 {
		t.Fatalf("the entry: %+v", e)
	}
	s.push(&e.head)
	s.settle("its results", func() bool { return e.open && e.shown != nil })
	if len(e.shown.cards) != 2 {
		t.Fatalf("%d cards", len(e.shown.cards))
	}
	c := e.shown.cards[0]
	if !c.plain || !c.walk || len(c.walked) != 3 {
		t.Fatalf("the walk's card: plain %v walk %v, %d varbinds", c.plain, c.walk, len(c.walked))
	}
	// Named and written as Operations names and writes them.
	if w := c.walked[0]; w.name != "ifType.1" || w.value != "ethernetCsmacd(6)" {
		t.Errorf("a varbind kept: %+v", w)
	}
	if w := c.walked[1]; w.value != "1,234,567" || w.raw != "1234567" {
		t.Errorf("a counter kept: %+v", w)
	}
	if e.shown.cards[1].res.Error != "request timeout" {
		t.Errorf("the target that did not answer: %+v", e.shown.cards[1].res)
	}
	s.frame()
	s.push(&e.head)
	if e.open {
		t.Error("it stayed open")
	}
}

func TestEntriesAreDeletedSelectedAndCleared(t *testing.T) {
	s := newShell(t, 1400)
	for i := range 4 {
		s.app.keep(map[string]any{"id": fmt.Sprint("e", i), "operation": "GET", "oid": "1.3.6.1.2.1.1.3.0", "success": true,
			"timestamp": fmt.Sprintf("2026-12-15T10:0%d:00.000Z", 4-i)})
	}
	p := openHistory(s, 4)
	s.push(&p.entry("e0").del)
	s.settle("the delete", func() bool { return len(s.said) > 0 && s.app.historySize() == 3 && len(p.entries) == 3 })
	if !slices.Equal(s.said, []string{"Entry removed from history."}) {
		t.Errorf("said %v", s.said)
	}

	s.push(&p.selectBtn)
	if !p.selectMode {
		t.Fatal("not selecting")
	}
	s.push(&p.entry("e1").head)
	s.push(&p.entry("e3").head)
	if len(p.selected) != 2 || p.entry("e1").open {
		t.Fatalf("selected %v", p.selected)
	}
	s.push(&p.deleteSel)
	s.settle("the bulk delete", func() bool { return s.app.historySize() == 1 && len(p.entries) == 1 && len(p.selected) == 0 })
	if p.entries[0].id != "e2" {
		t.Errorf("kept %s", p.entries[0].id)
	}
	s.push(&p.selectAll)
	if len(p.selected) != 1 {
		t.Errorf("select all: %v", p.selected)
	}
	s.push(&p.selectNone)
	if len(p.selected) != 0 {
		t.Errorf("select none: %v", p.selected)
	}

	s.push(&p.clearBtn)
	if !p.clearAsked || s.app.historySize() != 1 {
		t.Fatal("cleared without asking")
	}
	s.push(&p.clearNo)
	if p.clearAsked || s.app.historySize() != 1 {
		t.Fatal("cancelling cleared it")
	}
	s.push(&p.clearBtn)
	s.push(&p.clearYes)
	s.settle("the clear", func() bool { return s.app.historySize() == 0 && len(p.entries) == 0 })
}

func TestTwoWalksAreCompared(t *testing.T) {
	s := newShell(t, 1400)
	s.app.keep(
		walkEntry("b", "2026-12-15T09:30:00.000Z", map[string]any{
			".1.3.6.1.2.1.2.2.1.10.1": 5.0, ".1.3.6.1.2.1.2.2.1.10.2": 9.0, ".1.3.6.1.2.1.2.2.1.10.10": 1.0}),
		map[string]any{"id": "get", "operation": "GET", "oid": "1.3", "success": true, "timestamp": "2026-12-15T09:20:00.000Z"},
		walkEntry("a", "2026-12-15T09:10:00.000Z", map[string]any{
			".1.3.6.1.2.1.2.2.1.10.1": 5.0, ".1.3.6.1.2.1.2.2.1.10.2": 7.0}),
	)
	p := openHistory(s, 3)
	s.push(&p.diffBtn)
	s.push(&p.entry("get").head)
	if p.diffA != nil {
		t.Fatal("a GET was taken for a comparison")
	}
	s.push(&p.entry("a").head)
	s.push(&p.entry("b").head)
	if p.diffA != p.entry("a") || p.diffB != p.entry("b") {
		t.Fatal("not picked")
	}
	s.frame()
	s.push(&p.compareBtn)
	s.settle("the comparison", func() bool { return p.diff != nil })
	d := p.diff
	var got []string
	for _, r := range d.rows {
		got = append(got, r.status+" "+r.oid+" "+r.a+">"+r.b)
	}
	want := []string{
		"identical .1.3.6.1.2.1.2.2.1.10.1 5>5",
		"modified .1.3.6.1.2.1.2.2.1.10.2 7>9",
		"added .1.3.6.1.2.1.2.2.1.10.10 >1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows\n%v\nwant\n%v", got, want)
	}
	if n := len(d.visible()); n != 2 {
		t.Errorf("%d shown without the identical ones", n)
	}
	d.identical.Value = true
	if n := len(d.visible()); n != 3 {
		t.Errorf("%d shown with them", n)
	}
	s.frame()
	s.push(&d.done)
	if p.diff != nil {
		t.Error("the comparison stayed open")
	}
	// Picked again, an entry is let go.
	s.push(&p.entry("a").head)
	if p.diffA != nil || p.diffB == nil {
		t.Error("not let go")
	}
}

func TestTheRecentListOpensItsEntry(t *testing.T) {
	s := newShell(t, 1400)
	o := &s.u.ops
	for range 3 {
		o.tab.Selected = opGet
		o.oid[opGet].SetText("1.3.6.1.2.1.1.3.0")
		s.frame()
		o.shown = nil
		s.u.runOperation(opGet, "v2c")
		s.settle("the operation", func() bool { return o.shown != nil })
	}
	s.settle("the recent list", func() bool { return len(o.recent.rows) == 3 })
	p := &s.u.history
	p.search.SetText("nothing matches this")
	s.frame()
	want := o.recent.rows[1].id
	s.fromBar(panelRecent, &o.recent.rows[1].click)
	if tabs[s.u.tab.Selected].id != tabHistory {
		t.Fatalf("tab %d", s.u.tab.Selected)
	}
	s.settle("the entry", func() bool { e := p.entry(want); return e != nil && e.open && e.shown != nil })
	if p.flash != want || p.reveal != "" || p.search.Text() != "" {
		t.Errorf("flash %q reveal %q search %q", p.flash, p.reveal, p.search.Text())
	}
}
