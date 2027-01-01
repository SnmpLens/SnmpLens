package native

import (
	"context"
	"errors"
	"slices"
	"testing"

	"SnmpLens/internal/app"
	"SnmpLens/internal/assistant"
	"SnmpLens/pkg/devicesheet"
)

func TestANameIsFoundAsAWord(t *testing.T) {
	for _, c := range []struct {
		text, name string
		at         int
	}{
		{"the core-1 is down", "core-1", 4},
		{"core-10 and **core-1**.", "core-1", 14},
		{"core-1.example.com", "core-1", -1},
		{"See core-1.", "core-1", 4},
		{"core-1: down", "core-1", 0},
		{"10.0.0.12, 10.0.0.1", "10.0.0.1", 11},
		{"10.0.0.1:1161", "10.0.0.1", -1},
		{"10.0.0.1:1161", "10.0.0.1:1161", 0},
		{"110.0.0.1", "10.0.0.1", -1},
		{"1.10.0.0.1", "10.0.0.1", -1},
		{"l’équipement « Cœur » répond", "Cœur", 19},
		{"it is on", "on", -1},
		{"nothing", "", -1},
	} {
		if got := wordIn(c.text, c.name); got != c.at {
			t.Errorf("%q in %q: %d, want %d", c.name, c.text, got, c.at)
		}
	}
}

// The devices an answer names are under it, and lead to their sheet, or to the map
// when it is on screen.
func TestTheDevicesAnAnswerNamesAreOpened(t *testing.T) {
	s, p := openSites(t)
	s.allowed().withAgent()
	id := p.graph.Nodes[0].ID
	node := p.byID[id]
	// Beside those of the map, which goes by the targets each time it reads them again.
	s.app.book = &app.TargetBook{List: append(slices.Clone(s.app.book.List), app.Target{Address: "10.9.9.9", Label: "Old printer", Enabled: true})}
	s.app.device = func(context.Context, string, devicesheet.Section) (devicesheet.Sheet, error) {
		return devicesheet.Sheet{}, errors.New("it did not answer")
	}
	a := s.openAssistant()
	say := func(text string) *chatEntry {
		s.lastAsked(a, "and?")
		s.u.assistantSaid(a.gen, assistant.Event{Kind: assistant.Text, Text: text})
		s.u.assistantSaid(a.gen, assistant.Event{Kind: assistant.Done})
		s.frame()
		return a.entries[len(a.entries)-1]
	}
	e := say("Two things: Old printer does not answer, and `" + node.Name + "` has a bad cable. Old printer again.")
	if len(e.names) != 2 || e.names[0].address != "10.9.9.9" || e.names[1].address != node.Address {
		t.Fatalf("named: %+v", e.names)
	}
	s.push(&e.names[1].click)
	s.settle("the device", func() bool { return p.selected == id })
	if s.u.sheet.open {
		t.Error("its sheet is opened over the map")
	}
	s.u.tab.Selected = indexOf(tabTraps)
	s.frame()
	s.push(&e.names[0].click)
	s.frame()
	if !s.u.sheet.open || s.u.sheet.device != "10.9.9.9" {
		t.Errorf("the sheet: %v, %q", s.u.sheet.open, s.u.sheet.device)
	}
	if e := say("Nothing else."); len(e.names) != 0 {
		t.Errorf("named by an answer that names none: %+v", e.names)
	}
}
