package native

import (
	"context"
	"log"
	"maps"
	"slices"
	"sort"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/storage"
)

// The sessions are read when the window opens and whenever one starts or stops, here
// or in another window of a server. The readings stored of one are read when it is first
// drawn, and once: what it reads after that, the supervision tells. Read as the window
// opened, forty sessions were 1.7 MB, a minute of a bad line for charts nobody had asked
// to see.

// curves is how far reading what is stored of a session has got.
type curves uint8

const (
	curvesAsked curves = iota + 1
	curvesRead
	// curvesMissed were refused, or are of a session that is gone: not asked again
	// until the sessions are read again, since a frame would ask as the last one did.
	curvesMissed
)

// reloads is the reading of the sessions that goes on beside the window: one at a time,
// and what is asked meanwhile is one more after it.
type reloads struct{ running, asked, fresh bool }

// reload reads the sessions again. What was read of them is kept, unless fresh: another
// supervision has readings of its own, and one that was away has some this window missed.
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
	running, there := map[string]bool{}, map[string]bool{}
	for _, id := range src.MonitorRunning() {
		running[id] = true
	}
	for _, s := range all {
		there[s.ID] = true
	}
	m.mu.Lock()
	m.sessions, m.running = all, running
	m.watch.rev++
	maps.DeleteFunc(m.overrun, func(id string, _ monitor.Overrun) bool { return !running[id] })
	maps.DeleteFunc(m.series, func(id string, _ map[string][]point) bool { return !there[id] })
	maps.DeleteFunc(m.stored, func(id string, c curves) bool { return fresh || c == curvesMissed || !there[id] })
	maps.DeleteFunc(m.watch.latest, func(id string, _ *round) bool { return fresh || !there[id] })
	maps.DeleteFunc(m.watch.asked, func(id string, _ bool) bool { return fresh || !there[id] })
	m.mu.Unlock()
	m.standSoon()
	m.setStatus(message{key: "native.status.noDashboard"})
	return nil
}

// wantLocked has what is stored of some sessions read, when it is not: the window says
// which ones it draws, as it draws them.
func (m *model) wantLocked(ids ...string) {
	if m.src == nil {
		return
	}
	for _, id := range ids {
		if m.stored[id] == 0 {
			m.stored[id] = curvesAsked
			m.asked = append(m.asked, id)
		}
	}
	if len(m.asked) > 0 && !m.asking {
		m.asking = true
		go m.readAsked()
	}
}

// readAsked reads what is stored of the sessions asked for, drawn as each comes, until
// there are none left.
func (m *model) readAsked() {
	for {
		m.mu.Lock()
		src, of := m.src, m.asked
		m.asked, m.asking = nil, len(of) > 0
		m.mu.Unlock()
		if len(of) == 0 {
			return
		}
		if err := src.Readings(context.Background(), keepPoints, of, m.takeCurves); err != nil {
			log.Printf("native: reading what the sessions have read: %v", err)
		}
		m.mu.Lock()
		for _, id := range of {
			if m.stored[id] == curvesAsked {
				m.stored[id] = curvesMissed
			}
		}
		m.mu.Unlock()
		m.invalidate()
	}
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
	m.series[c.ID], m.stored[c.ID] = byOID, curvesRead
}

// takeSamples is what a session has just read.
func (m *model) takeSamples(session string, points []monitor.Point) {
	defer m.invalidate()
	m.mu.Lock()
	defer m.mu.Unlock()
	last := m.watch.latest[session].with(taken(points))
	m.watch.latest[session] = last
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
	if m.stored[session] == 0 {
		for oid, ps := range byOID {
			from := slices.IndexFunc(ps, func(p point) bool { return last.at.Sub(p.at) <= tail })
			if from > 0 {
				byOID[oid] = slices.Clone(ps[from:])
			}
		}
	}
}

// keepNewest keeps the newest keepPoints readings of each of n targets.
func keepNewest(ps []point, n int) []point {
	if limit := keepPoints * max(1, n); len(ps) > limit {
		return ps[len(ps)-limit:]
	}
	return ps
}
