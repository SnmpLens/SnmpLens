package native

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
)

// above is the size of the toolbar, of its panels' buttons and of the line under the
// map: the same twice, and nothing around the map moved.
func (s *shell) above() []D {
	var out []D
	gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: s.size}, Now: time.Now()}
	for _, w := range []layout.Widget{s.u.mapToolbar, s.u.mapStatus} {
		out = append(out, w(gtx))
	}
	for _, b := range s.u.panelButtons(barFits[0]) {
		out = append(out, D{Size: image.Pt(b.Width(gtx), 0)})
	}
	return out
}

// The devices are asked over and over while the map is watched, and nothing over
// it moves for that: what is being read is said on the map.
func TestNothingMovesWhileAMapIsRead(t *testing.T) {
	s, p := openFloor(t, floorVLANs)
	s.settle("the layers", func() bool { return p.layers.stop == nil && !p.stale })
	still := s.above()
	same := func(what string) {
		t.Helper()
		if now := s.above(); !slices.Equal(still, now) {
			t.Errorf("%s: the toolbar and the line under the map were\n%v and are\n%v", what, still, now)
		}
	}
	s.app.netMu.Lock() // nothing answers

	s.u.readMap(p.shown(), p.devicesOf(p.shown()), true, false)
	s.frame()
	if same("a round of the period"); strings.Contains(s.drawn(), "Asking the devices") {
		t.Error("it is said at once")
	}
	p.began = p.began.Add(-busyPatience)
	s.frame()
	s.wants("Asking the devices", "Stop")
	for _, pr := range []app.TopologyProgress{{Walked: 3, Pending: 118}, {Walked: 11, Pending: 40, Tables: true}} {
		p.progress = &pr
		s.frame()
		same("a round that goes on")
	}
	s.wants("Reading the MAC tables: 11 of 51")

	// Asked for by a person, it takes the place of the period's and is said at once.
	before := p.round
	s.push(&p.refresh)
	if p.round == before || !p.byHand {
		t.Fatalf("round %d after %d, asked for %v", p.round, before, p.byHand)
	}
	same("a round asked for")
	s.wants("Asking the devices")
	s.push(&p.stop)
	if p.reading != nil {
		t.Error("it goes on")
	}
	same("a round stopped")
	s.app.netMu.Unlock()
	if s.frame(); strings.Contains(s.drawn(), "Asking the devices") {
		t.Error("it is still said")
	}
}

// A time is as wide whatever its digits.
func TestATimeIsAsWideWhateverItSays(t *testing.T) {
	s := newShell(t, 1200)
	gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: s.size}}
	width := func(l kit.LabelStyle) int { return s.u.timed(l)(gtx).Size.X }
	ones, eights := s.u.th.Label(13, s.u.th.C.Text, "11:11:11"), s.u.th.Label(13, s.u.th.C.Text, "08:48:48")
	if a, b := width(ones), width(eights); a != b {
		t.Errorf("%d and %d", a, b)
	}
}
