package native

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/watch"
)

// watchNet is a network watched by the bundled models, whose readings a test sets by what
// they are about.
type watchNet struct {
	t   *testing.T
	s   *shell
	mu  sync.Mutex
	all []storage.Session
	// stopped are the sessions that do not poll, stand what is in alert.
	stopped map[string]bool
	stand   []monitor.Standing
	// says is what a value reads, by the name of its part and its quantity.
	says func(device string, v *watchedValue, part string) *float64
	at   time.Time
	// has is what the database keeps, by reading: it is asked from another goroutine than
	// the window's, whose devices it must not look at.
	has map[string][]stored
}

// stored is a reading of a device in the database: what it is around, and the shape of its
// curve.
type stored struct {
	target      string
	value, seed float64
}

func (n *watchNet) MonitorLoadSessions() ([]storage.Session, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]storage.Session{}, n.all...), nil
}

func (n *watchNet) MonitorRunning() (out []string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, s := range n.all {
		if !n.stopped[s.ID] {
			out = append(out, s.ID)
		}
	}
	return out
}

func (n *watchNet) Readings(context.Context, int, []string, func(team.SessionCurves)) error {
	return nil
}

func (n *watchNet) Standing() ([]monitor.Standing, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]monitor.Standing{}, n.stand...), nil
}

func ports(n int) (out []preset.Instance) {
	for i := range n {
		out = append(out, preset.Instance{Suffix: fmt.Sprint(i + 1), Label: fmt.Sprintf("GigabitEthernet1/0/%d", i+1)})
	}
	return out
}

// add gives a device a model, with the rows it finds there.
func (n *watchNet) add(address, name, site, kind, file string, rows ...preset.Instance) {
	found := map[string][]preset.Instance{}
	p, _, err := preset.LoadFile("../../presets/" + file)
	if err != nil {
		n.t.Fatal(err)
	}
	for _, w := range p.Widgets {
		if w.Discover != nil {
			found[strings.TrimPrefix(w.Discover.Walk, ".")] = rows
			if strings.HasSuffix(w.Discover.Walk, "25.3.3.1.2") {
				found[strings.TrimPrefix(w.Discover.Walk, ".")] = []preset.Instance{{Suffix: "1"}, {Suffix: "2"}}
			}
		}
	}
	id := address + " " + file
	n.all = append(n.all, follows(n.t, id, file, address, found))
	book := n.s.app.book
	for _, t := range book.List {
		if t.Address == address {
			return
		}
	}
	book.List = append(book.List, app.Target{Address: address, Label: name, Enabled: true})
	book.SetPlace(address, app.TargetPlace{Site: site})
	if n.s.u.network.topo.seen == nil {
		n.s.u.network.topo.seen = map[string]*mapSeen{}
	}
	n.s.u.network.topo.seen[address] = &mapSeen{Sighting: topology.Sighting{Address: address, Name: name, Kind: kind}}
}

// show opens the Monitoring tab on it.
func (n *watchNet) show() {
	n.t.Helper()
	n.s.u.m.mu.Lock()
	n.s.u.m.src = n
	n.s.u.m.mu.Unlock()
	if err := n.s.u.m.reload(true); err != nil {
		n.t.Fatal(err)
	}
	n.s.app.monMu.Lock()
	n.s.app.kept = map[string]storage.Session{}
	for _, sess := range n.all {
		n.s.app.kept[sess.ID] = sess
	}
	n.s.app.monMu.Unlock()
	n.s.u.tab.Selected = indexOf(tabMonitor)
	n.store()
	n.s.app.fakeDash.steps = n.steps
	n.s.frame()
	n.read()
	n.s.settle("what is in alert", func() bool {
		n.s.u.m.mu.Lock()
		defer n.s.u.m.mu.Unlock()
		return n.s.u.m.watch.stand != nil && len(n.s.u.m.watch.stand.raised)+len(n.s.u.m.watch.stand.silent) == len(n.stand)
	})
	n.s.frame()
}

// read has every session read once.
func (n *watchNet) read() {
	n.at = time.Now()
	book := &n.s.u.watching.book
	silent := map[string]bool{}
	for _, o := range n.stand {
		silent[o.Target] = silent[o.Target] || o.Kind == monitor.KindSilent
	}
	by := map[string][]monitor.Point{}
	for i, d := range book.devices {
		for _, part := range d.parts {
			for _, v := range part.values {
				value := n.says(n.s.u.deviceName(d.address), v, part.name)
				p := monitor.Point{Target: d.address, OID: v.reading, Timestamp: n.at.Add(-time.Duration(i%50) * time.Second).UTC().Format(time.RFC3339Nano),
					Value: value, ResponseTimeMs: 4 + i%20, SnmpType: "Gauge32"}
				switch {
				case silent[d.address]:
					p.Value, p.Error = nil, "request timeout"
				case strings.Contains(v.own, "Uptime"):
					p.SnmpType = "TimeTicks"
				}
				if n.stopped[v.session.ID] {
					continue
				}
				by[v.session.ID] = append(by[v.session.ID], p)
			}
		}
	}
	for id, points := range by {
		n.s.u.m.takeSamples(id, points)
	}
	n.s.frame()
	n.s.frame()
}

// store writes what every session has read into the database, before the window asks.
func (n *watchNet) store() {
	silent := map[string]bool{}
	for _, o := range n.stand {
		silent[o.Target] = silent[o.Target] || o.Kind == monitor.KindSilent
	}
	b := &watchBook{}
	b.follow(frame{monitor: n.all, watch: watchNews{rev: 1}}, "", named(n.t))
	has := map[string][]stored{}
	for i, d := range b.devices {
		if silent[d.address] {
			continue
		}
		name := d.address
		for _, t := range n.s.app.book.List {
			if t.Address == d.address {
				name = t.Label
			}
		}
		for _, part := range d.parts {
			for _, v := range part.values {
				if value := n.says(name, v, part.name); value != nil && !n.stopped[v.session.ID] {
					has[v.reading] = append(has[v.reading], stored{d.address, *value, float64(i*7 + len(part.key) + quantityAt(v))})
				}
			}
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.has = has
}

// steps is what the database has of a reading: a curve around what it reads now.
func (n *watchNet) steps(oid, from, to string, stepSec int) (out []storage.Bucket) {
	n.mu.Lock()
	defer n.mu.Unlock()
	start, _ := time.Parse(time.RFC3339Nano, from)
	end, _ := time.Parse(time.RFC3339Nano, to)
	for _, r := range n.has[oid] {
		k := 0
		for at := start; at.Before(end); at = at.Add(time.Duration(stepSec) * time.Second) {
			k++
			x := float64(k) * 60 / math.Max(end.Sub(start).Seconds()/float64(stepSec), 1)
			y := r.value * (0.96 + 0.02*math.Sin(x/3+r.seed) + 0.02*math.Sin(x*1.3+r.seed*2) - 0.12*math.Max(0, 1-x/60))
			ms := 5 + math.Abs(3*math.Sin(x+r.seed))
			out = append(out, storage.Bucket{Target: r.target, OID: oid, Timestamp: at.UTC().Format(time.RFC3339Nano), AvgValue: &y, MinValue: &y, MaxValue: &y, AvgLatency: &ms, Count: 1})
		}
	}
	return out
}

// raise has the supervision hold a part of a device in alert.
func (n *watchNet) raise(address, part string, q watch.Quantity, ago time.Duration) {
	n.t.Helper()
	b := &watchBook{}
	b.follow(frame{monitor: n.all, watch: watchNews{rev: 1}}, "", named(n.t))
	d := b.of[address]
	if d == nil {
		n.t.Fatalf("%s is not watched", address)
	}
	for _, p := range d.parts {
		for _, v := range p.values {
			if p.name == part && v.place.Quantity == q {
				n.stand = append(n.stand, monitor.Standing{SessionID: v.session.ID, Target: address, OID: v.reading, Since: time.Now().Add(-ago).UTC().Format(time.RFC3339Nano)})
				return
			}
		}
	}
	n.t.Fatalf("%s has no %s of %s: %q", address, q, part, partNames(d))
}

func (n *watchNet) silence(address string, ago time.Duration) {
	for _, s := range n.all {
		if s.Targets[0] == address {
			n.stand = append(n.stand, monitor.Standing{SessionID: s.ID, Target: address, Kind: monitor.KindSilent, Since: time.Now().Add(-ago).UTC().Format(time.RFC3339Nano)})
			return
		}
	}
	n.t.Fatalf("%s is not watched", address)
}

// office is a network of a head office and two branches: what is wrong of it is an access
// switch's port, a file server's disk, and an uninterruptible supply that says nothing.
func office(t *testing.T, s *shell, each int) *watchNet {
	n := &watchNet{t: t, s: s, stopped: map[string]bool{}}
	s.app.book.List = nil
	disks := []preset.Instance{{Suffix: "1", Label: "Physical memory"}, {Suffix: "31", Label: "/"}, {Suffix: "32", Label: "/data"}, {Suffix: "33", Label: "/var"}}
	at := 0
	next := func() string { at++; return fmt.Sprintf("10.0.%d.%d", at/200, at%200+1) }
	for _, site := range []string{"Paris", "Lyon", "Nantes"} {
		short := strings.ToLower(site[:3])
		for i := range each {
			sw := next()
			n.add(sw, fmt.Sprintf("sw-%s-%02d", short, i+1), site, "switch", "port-traffic.json", ports(24)...)
			n.add(sw, "", site, "switch", "host-resources.json")
			srv := next()
			n.add(srv, fmt.Sprintf("srv-%s-%02d", short, i+1), site, "host", "host-resources.json")
			n.add(srv, "", site, "host", "disk-space.json", disks...)
		}
		n.add(next(), "ups-"+short, site, "ups", "ups.json")
	}
	n.says = func(device string, v *watchedValue, part string) *float64 {
		seed := float64(len(device)*3+int(device[len(device)-1])*7+len(part)*5+int(part[len(part)-1])*3) + float64(quantityAt(v)*11)
		x := math.Abs(math.Sin(seed)) * 55
		switch q := v.place.Quantity; {
		case device == "sw-par-01" && part == "Gi1/0/24" && q == watch.InUse:
			x = 94
		case device == "srv-lyo-01" && part == "/data" && q == watch.Used:
			x = 96
		case device == "srv-nan-01" && v.place.Family == watch.Processor:
			x = 93
		case q == watch.InErrors || q == watch.OutErrors:
			x = 0
		case q == watch.InBits || q == watch.OutBits:
			x *= 1e6
		case q == watch.Left:
			x *= 10
		case q == watch.Uptime:
			x = 8640000 * (3 + x)
		case q == watch.State || v.states != nil:
			x = 3
		}
		return &x
	}
	return n
}
