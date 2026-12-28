package native

import (
	"context"
	"log"
	"maps"
	"strings"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/monitor"
)

// What the Monitoring page has of the supervision: what each session read last, and what
// is in alert. The readings before the last are of the sessions somebody looks into
// (reload.go): kept of five hundred devices, they would be gigabytes.

// curveOf is one curve of a session: something it reads, of one of its devices.
type curveOf struct{ reading, target string }

// round is what a session read last, by curve. It is never written once it is one: the
// window draws it while the next one arrives.
type round struct {
	at time.Time
	of map[curveOf]point
}

// with is a round, and what was read since over it.
func (r *round) with(points map[curveOf]point) *round {
	next := &round{of: make(map[curveOf]point, len(points))}
	if r != nil {
		next.at = r.at
		maps.Copy(next.of, r.of)
	}
	for k, p := range points {
		if was, ok := next.of[k]; ok && was.at.After(p.at) {
			continue
		}
		next.of[k] = p
		if p.at.After(next.at) {
			next.at = p.at
		}
	}
	return next
}

// standing is what was in alert when it was asked: since when each curve of a session is
// out of its limits, and each device silent. Never written once it is one.
type standing struct {
	raised map[curveIn]time.Time
	silent map[curveIn]time.Time // with no reading
}

// curveIn is a curve and the session it is of.
type curveIn struct {
	session string
	curveOf
}

func standingOf(list []monitor.Standing) *standing {
	s := &standing{raised: map[curveIn]time.Time{}, silent: map[curveIn]time.Time{}}
	for _, o := range list {
		since, err := time.Parse(time.RFC3339Nano, o.Since)
		if err != nil {
			since = time.Unix(0, 0)
		}
		if o.Kind == monitor.KindSilent {
			s.silent[curveIn{o.SessionID, curveOf{target: o.Target}}] = since
			continue
		}
		s.raised[curveIn{o.SessionID, curveOf{o.OID, o.Target}}] = since
	}
	return s
}

// watchNews is the page's part of the model.
type watchNews struct {
	// rev goes up when the sessions are not as they were.
	rev    int
	latest map[string]*round
	// asked are the sessions whose last readings are being read from the database, or
	// could not be.
	asked map[string]bool
	stand *standing
	// standing is the asking for it: one at a time, and what is asked for meanwhile is
	// one more after it.
	standing reloads
}

// tail is how much is kept of a session that nobody looks into: what is read of it from
// the database, once somebody does, may lack its last seconds (unwritten).
const tail = 2 * unwritten

// taken are a session's points as the page has them.
func taken(points []monitor.Point) map[curveOf]point {
	out := make(map[curveOf]point, len(points))
	for _, p := range points {
		t, _ := time.Parse(time.RFC3339Nano, p.Timestamp)
		out[curveOf{p.OID, p.Target}] = point{at: t, target: p.Target, value: p.Value, delta: p.Delta, rate: p.Rate,
			latency: p.ResponseTimeMs, err: p.Error, typ: p.SnmpType}
	}
	return out
}

// lastLocked has what the sessions read last read from the database, of those that have
// read nothing since the window opened.
func (m *model) lastLocked() {
	if m.src == nil {
		return
	}
	var of []string
	for _, s := range m.sessions {
		if m.watch.latest[s.ID] == nil && !m.watch.asked[s.ID] {
			m.watch.asked[s.ID] = true
			of = append(of, s.ID)
		}
	}
	if len(of) == 0 {
		return
	}
	src := m.src
	go func() {
		if err := src.Readings(context.Background(), 1, of, m.takeLast); err != nil {
			log.Printf("native: reading what the sessions read last: %v", err)
		}
		m.invalidate()
	}()
}

// takeLast is what the database has of a session's last round.
func (m *model) takeLast(c team.SessionCurves) {
	points := map[curveOf]point{}
	for _, k := range c.Curves {
		rs := k.Readings()
		if len(rs) == 0 {
			continue
		}
		r := rs[len(rs)-1]
		points[curveOf{k.OID, k.Target}] = point{at: time.UnixMilli(r.AtMs).UTC(), target: k.Target, value: r.Value, delta: r.Delta, rate: r.Rate,
			latency: r.TookMs, err: r.Error, typ: r.Type}
	}
	m.mu.Lock()
	if len(points) > 0 {
		m.watch.latest[c.ID] = m.watch.latest[c.ID].with(points)
	}
	m.mu.Unlock()
	m.invalidate()
}

// standSoon has what is in alert asked again, beside whoever says so.
func (m *model) standSoon() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.src == nil {
		return
	}
	m.watch.standing.asked = true
	if m.watch.standing.running {
		return
	}
	m.watch.standing.running = true
	go func() {
		for {
			m.mu.Lock()
			src := m.src
			if m.watch.standing = (reloads{running: m.watch.standing.asked}); !m.watch.standing.running {
				m.mu.Unlock()
				return
			}
			m.mu.Unlock()
			// A server that does not say yet leaves the page without: what is out of its
			// limits still shows as worth a look.
			list, err := src.Standing()
			if err != nil {
				continue
			}
			s := standingOf(list)
			m.mu.Lock()
			m.watch.stand = s
			m.mu.Unlock()
			m.invalidate()
		}
	}()
}

// changesStanding says whether an event begins or ends an alert about what is watched.
func changesStanding(e events.Event) bool {
	return strings.HasPrefix(e.Kind, "threshold.") || strings.HasPrefix(e.Kind, "reachability.")
}

// watchedLocked is what each session read last and what is in alert, for a page that says
// it: what nobody read yet is asked.
func (m *model) watchedLocked() watchNews {
	n := watchNews{rev: m.watch.rev, latest: maps.Clone(m.watch.latest), stand: m.watch.stand}
	m.lastLocked()
	return n
}
