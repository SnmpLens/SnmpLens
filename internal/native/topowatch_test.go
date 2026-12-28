package native

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
)

// The devices of a map nobody asked to follow are counted under it and listed, to begin
// with them all; one of them offers it by itself, and one that is watched says how it is.
func TestTheMapSaysWhatIsNotWatched(t *testing.T) {
	s, p := openMap(t)
	left := s.u.unwatched()
	if len(left) < 2 {
		t.Fatalf("%d devices are not watched", len(left))
	}
	node := p.byID[left[0]]
	address, on := s.u.targetOf(node.ID)
	if address == "" || on {
		t.Fatalf("%s is the target %q, watched %v", node.ID, address, on)
	}
	s.push(&p.watch.missing)
	if p.board != boardUnwatched {
		t.Fatal("the line under the map opens nothing")
	}
	s.wants(s.u.tr.T("native.map.unwatched.count", "count", len(left)), "Devices that are not watched")
	s.push(&p.watch.all)
	a := s.u.watching.adding
	if a == nil || len(a.of.devices()) != len(left) {
		t.Fatalf("Watch… opens on %+v", a)
	}
	s.press("⎋", 0)
	if s.u.watching.adding != nil {
		t.Fatal("Escape leaves it open")
	}

	p.choose(chosen{node: node.ID})
	s.frame()
	s.push(&p.watch.begin)
	if a = s.u.watching.adding; a == nil || !slices.Equal(a.of.devices(), []string{address}) {
		t.Fatalf("on one device: %+v", a)
	}
	s.u.closeWatch()

	// Watched, it is out of the list and its details say what is read of it.
	showSessions(s, []storage.Session{follows(t, "ports", "port-traffic.json", address, twoPorts)}, map[string]bool{"ports": true}, nil)
	if now := s.u.unwatched(); len(now) != len(left)-1 || slices.Contains(now, node.ID) {
		t.Errorf("still not watched: %q", now)
	}
	s.wants("2 ports", "See in Monitor")
	s.push(&p.watch.see)
	if tabs[s.u.tab.Selected].id != tabMonitor || s.u.watching.pane == nil || s.u.watching.pane.address != address {
		t.Error("it does not lead to the Monitoring page")
	}
}

func portsAt(index int) map[string][]preset.Instance {
	return map[string][]preset.Instance{"1.3.6.1.2.1.31.1.1.1.1": {{Suffix: strconv.Itoa(index), Label: "Uplink"}}}
}

// A link followed at one end says so, and that the other end is the same cable.
func TestALinkSaysWhichEndIsWatched(t *testing.T) {
	s, p := openLarge(t)
	s.size.Y = 2000 // the whole of a link's details
	s.app.book = &app.TargetBook{List: []app.Target{{Address: "10.1.1.1", Label: "core", Enabled: true}, {Address: "10.1.1.10", Label: "access", Enabled: true}}}
	s.u.network.bookAt = time.Time{}
	s.settle("the targets", func() bool { return len(p.targets) == 2 && !p.stale && len(p.graph.Links) > 0 })
	i := slices.IndexFunc(p.graph.Links, func(l topology.Link) bool {
		a, _ := s.u.targetOf(l.A)
		b, _ := s.u.targetOf(l.B)
		return a != "" && b != "" && l.AIndex > 0 && l.BIndex > 0 && l.Wired()
	})
	if i < 0 {
		t.Fatalf("no link gives the number of its port: %+v", p.graph.Links)
	}
	l := p.graph.Links[i]
	p.choose(chosen{link: linkKey(l)})
	s.frame()
	if !s.u.offersWatch(l) {
		t.Fatal("a link nobody follows offers nothing")
	}
	// Its traffic was not read: the port is, at the end with the most links, then what of it
	// is to be watched is asked.
	s.app.traffic = func(device string, before *traffic.Reading) (*traffic.Reading, error) {
		return counting(func(string, int) (float64, float64) { return 5e6, 1e6 })(map[string][]int{device: {l.BIndex}}, nil)[device], nil
	}
	s.push(&p.flow.watch)
	s.settle("what to watch of the port", func() bool { return s.u.network.traffic.watch != nil })
	if d := s.u.network.traffic.watch; d.of != "10.1.1.10" || len(d.ports) != 1 || d.ports[0].Index != l.BIndex {
		t.Errorf("to be watched: port %d of %s", d.ports[0].Index, d.of)
	}
	s.press(key.NameEscape, 0)
	if s.u.network.traffic.watch != nil {
		t.Fatal("Escape leaves it open")
	}
	address, _ := s.u.targetOf(l.A)
	showSessions(s, []storage.Session{follows(t, "ports", "port-traffic.json", address, portsAt(l.AIndex))}, map[string]bool{"ports": true}, nil)
	s.frame()
	if s.u.offersWatch(l) {
		t.Error("offered again though it is followed")
	}
	s.wants("The other end is the same cable", "alert above 90 %")
	if of := s.u.watching.curves.of; len(of) != 1 {
		t.Errorf("%d curves for one port", len(of))
	}
	s.push(&p.watch.limits[0])
	if s.u.watching.limits == nil || !strings.Contains(s.u.watching.limits.name, "Uplink") {
		t.Fatalf("its limit: %+v", s.u.watching.limits)
	}
	s.wants("Uplink")
	s.press("⎋", 0)
	if s.u.watching.limits != nil {
		t.Error("Escape leaves the limit open")
	}
}
