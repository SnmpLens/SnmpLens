package native

import (
	"context"
	"log"
	"slices"
	"sort"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/storage"
)

// The sessions are read when the window opens and whenever one starts or stops, here
// or in another window of a server. Their stored readings are read once, a session at a
// time and drawn as each comes: what they read after that, the supervision tells.

// reloads is the reading that goes on beside the window: one at a time, and what is
// asked meanwhile is one more after it.
type reloads struct{ running, asked, fresh bool }

// reload reads the sessions again, and the readings of those this window has none of:
// of every one when fresh.
func (m *model) reload(fresh bool) error {
	m.mu.Lock()
	src := m.src
	m.mu.Unlock()
	if src == nil {
		return nil
	}
	all, err := src.MonitorLoadSessions()
	if err != nil {
		return err
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].StartedAt < all[j].StartedAt })
	running := map[string]bool{}
	for _, id := range src.MonitorRunning() {
		running[id] = true
	}
	// Those that poll first, the newest of them first: what is being looked at.
	var of, still []string
	there := make(map[string]bool, len(all))
	m.mu.Lock()
	m.sessions, m.running = all, running
	for _, s := range slices.Backward(all) {
		switch there[s.ID] = true; {
		case m.read[s.ID] && !fresh:
		case running[s.ID]:
			of = append(of, s.ID)
		default:
			still = append(still, s.ID)
		}
	}
	for id := range m.overrun {
		if !running[id] {
			delete(m.overrun, id)
		}
	}
	for id := range m.series {
		if !there[id] {
			delete(m.series, id)
		}
	}
	for id := range m.read {
		if !there[id] {
			delete(m.read, id)
		}
	}
	m.mu.Unlock()
	m.invalidate()
	if of = append(of, still...); len(of) > 0 {
		err = src.Readings(context.Background(), keepPoints, of, m.takeCurves)
	}
	m.setStatus(message{key: "native.status.noDashboard"})
	return err
}

// reloadSoon has them read again beside whoever says so.
func (m *model) reloadSoon(fresh bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads.asked, m.reads.fresh = true, m.reads.fresh || fresh
	if m.reads.running {
		return
	}
	m.reads.running = true
	go func() {
		for {
			m.mu.Lock()
			fresh := m.reads.fresh
			if m.reads = (reloads{running: m.reads.asked}); !m.reads.running {
				m.mu.Unlock()
				return
			}
			m.mu.Unlock()
			if err := m.reload(fresh); err != nil {
				log.Printf("native: reloading the sessions: %v", err)
			}
		}
	}()
}

// takeCurves is what was read of a session, with the samples that have arrived since at
// its end.
func (m *model) takeCurves(c team.SessionCurves) {
	byOID := map[string][]point{}
	type curve struct{ oid, target string }
	last := map[curve]time.Time{}
	for _, k := range c.Curves {
		for _, r := range k.Readings() {
			at := time.UnixMilli(r.AtMs).UTC()
			byOID[k.OID] = append(byOID[k.OID], point{at: at, target: k.Target, value: r.Value, delta: r.Delta, rate: r.Rate,
				latency: r.TookMs, err: r.Error, typ: r.Type})
			last[curve{k.OID, k.Target}] = at
		}
	}
	defer m.invalidate()
	m.mu.Lock()
	defer m.mu.Unlock()
	targets := -1
	for _, s := range m.sessions {
		if s.ID == c.ID {
			targets = len(s.Targets)
		}
	}
	if targets < 0 {
		return // gone meanwhile
	}
	for oid, ps := range m.series[c.ID] {
		for _, p := range ps {
			// The stored ones are told to the millisecond.
			if p.at.Truncate(time.Millisecond).After(last[curve{oid, p.target}]) {
				byOID[oid] = append(byOID[oid], p)
			}
		}
	}
	for oid, ps := range byOID {
		slices.SortStableFunc(ps, func(a, b point) int { return a.at.Compare(b.at) })
		byOID[oid] = keepNewest(ps, targets)
	}
	m.series[c.ID], m.read[c.ID] = byOID, true
}

// takeSamples is what a session has just read.
func (m *model) takeSamples(session string, points []monitor.Point) {
	defer m.invalidate()
	m.mu.Lock()
	defer m.mu.Unlock()
	byOID := m.series[session]
	if byOID == nil {
		byOID = map[string][]point{}
		m.series[session] = byOID
	}
	targets := 1
	if i := slices.IndexFunc(m.sessions, func(s storage.Session) bool { return s.ID == session }); i >= 0 {
		targets = len(m.sessions[i].Targets)
	}
	for _, p := range points {
		t, _ := time.Parse(time.RFC3339Nano, p.Timestamp)
		byOID[p.OID] = keepNewest(append(byOID[p.OID], point{at: t, target: p.Target, value: p.Value, delta: p.Delta,
			rate: p.Rate, latency: p.ResponseTimeMs, err: p.Error, typ: p.SnmpType}), targets)
	}
}

func fromStored(p storage.DataPoint) point {
	t, _ := time.Parse(time.RFC3339Nano, p.Timestamp)
	return point{at: t, target: p.Target, value: p.Value, delta: p.Delta, rate: p.Rate, latency: p.ResponseTimeMs, err: p.Error, typ: p.SnmpType}
}

// keepNewest keeps the newest keepPoints readings of each of n targets.
func keepNewest(ps []point, n int) []point {
	if limit := keepPoints * max(1, n); len(ps) > limit {
		return ps[len(ps)-limit:]
	}
	return ps
}
