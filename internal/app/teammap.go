package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/topology"
)

// The rounds of the maps several windows have open, asked once (design/server.md):
// what a device said is given again to the next window that wants it while it is not
// older than that one accepts, and what one said last is kept for the day it does not
// answer, as a window that works alone keeps it in its own document.

const (
	// mapLinksAge and mapTablesAge are how old the neighbours and what the switches
	// have learnt may be at least, when a window does not ask for all of it now:
	// how often one that works alone reads them.
	mapLinksAge  = 5 * time.Minute
	mapTablesAge = 30 * time.Minute
	// mapKeepEvery is how often what was said last is written down.
	mapKeepEvery = time.Minute
)

// kept is what was read of each device, by its address, one reading of it at a time.
type kept[T any] struct {
	mu sync.Mutex
	of map[string]*keptOne[T]
}

type keptOne[T any] struct {
	turn chan struct{}
	at   time.Time
	v    T
}

// get gives what there is when good says that its time will do, and reads it
// otherwise. A reading given up is not kept.
func (k *kept[T]) get(ctx context.Context, address string, good func(at time.Time) bool, read func() T) (v T, at time.Time) {
	k.mu.Lock()
	one := k.of[address]
	if one == nil {
		if k.of == nil {
			k.of = map[string]*keptOne[T]{}
		}
		one = &keptOne[T]{turn: make(chan struct{}, 1)}
		k.of[address] = one
	}
	k.mu.Unlock()
	select {
	case one.turn <- struct{}{}:
	case <-ctx.Done():
		return v, at
	}
	defer func() { <-one.turn }()
	if !one.at.IsZero() && good(one.at) {
		return one.v, one.at
	}
	if v = read(); ctx.Err() == nil {
		one.v, one.at = v, time.Now()
	}
	return v, one.at
}

// forget lets go of the devices keep says no of.
func (k *kept[T]) forget(keep func(address string) bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	maps.DeleteFunc(k.of, func(address string, _ *keptOne[T]) bool { return !keep(address) })
}

// mapRounds is what the devices of the maps said.
type mapRounds struct {
	answers kept[string]
	looks   kept[mapLook]
	learnt  kept[topology.Learnt]

	mu sync.Mutex
	// since is when each device began to answer again.
	since map[string]time.Time
	// led are the devices that are no target and that a neighbour led to.
	led map[string]bool
	// last is what each said last, and unwritten the devices of which it is not kept yet.
	last      map[string]MapSeen
	unwritten map[string]bool
}

type mapLook struct {
	looked
	err error
}

// load reads what was said last before the server was started.
func (m *mapRounds) load(docs *tabled) (err error) {
	m.since, m.led, m.unwritten = map[string]time.Time{}, map[string]bool{}, map[string]bool{}
	m.last, err = docs.seen()
	return err
}

// write writes it down, less the devices that are no longer on any map: those that are
// neither targets, nor led to by one.
func (m *mapRounds) write(docs *tabled, listed map[string]bool) {
	m.mu.Lock()
	wanted := func(address string) bool { return listed[address] || m.led[address] }
	m.answers.forget(wanted)
	m.looks.forget(wanted)
	m.learnt.forget(wanted)
	var gone []string
	said := map[string]MapSeen{}
	for address, s := range m.last {
		if !wanted(address) {
			gone = append(gone, address)
			delete(m.last, address)
		} else if m.unwritten[address] {
			said[address] = s
		}
	}
	m.unwritten = map[string]bool{}
	m.mu.Unlock()
	if len(said)+len(gone) == 0 {
		return
	}
	if err := docs.keepSeen(said, gone); err != nil {
		logs.Warnf("server: what the devices of the maps said last cannot be written: %v", err)
		m.mu.Lock()
		defer m.mu.Unlock()
		for address := range said {
			m.unwritten[address] = true
		}
	}
}

// asksOnce are the questions of a round that began at began and accepts what is as
// old as oldest.
type asksOnce struct {
	*mapRounds
	now    asksNow
	began  time.Time
	oldest time.Duration
}

// good says what a time has to be, for what is read again every so often.
func (q asksOnce) good(every time.Duration) func(at time.Time) bool {
	old := q.oldest
	if old > 0 {
		old = max(old, every)
	}
	return func(at time.Time) bool { return !at.Before(q.began.Add(-old)) }
}

func (q asksOnce) answers(ctx context.Context, r snmp.SnmpRequest) string {
	address := r.Targets[0]
	why, _ := q.mapRounds.answers.get(ctx, address, q.good(0), func() string {
		why := q.now.answers(ctx, r)
		q.mu.Lock()
		defer q.mu.Unlock()
		if _, up := q.since[address]; why != "" {
			delete(q.since, address)
		} else if !up {
			q.since[address] = time.Now()
		}
		return why
	})
	return why
}

func (q asksOnce) looks(ctx context.Context, r snmp.SnmpRequest) (looked, error) {
	address := r.Targets[0]
	q.mu.Lock()
	since := q.since[address]
	q.mu.Unlock()
	good := q.good(mapLinksAge)
	l, at := q.mapRounds.looks.get(ctx, address, func(at time.Time) bool {
		// What it said before it stopped is not what it says now.
		return good(at) && !at.Before(since)
	}, func() mapLook {
		l, err := q.now.looks(ctx, r)
		return mapLook{l, err}
	})
	if err := ctx.Err(); err != nil {
		return looked{}, err
	}
	if l.err == nil {
		q.mu.Lock()
		if was := q.last[address]; was.At.Before(at) {
			// Where it was plugged in is of another reading.
			now := MapSeen{l.Sighting, at, was.Said}
			now.IP, now.Behind, now.Stations = was.IP, was.Behind, was.Stations
			q.last[address], q.unwritten[address] = now, true
		}
		q.mu.Unlock()
	}
	return l.looked, l.err
}

func (q asksOnce) learns(ctx context.Context, r snmp.SnmpRequest) topology.Learnt {
	l, _ := q.mapRounds.learnt.get(ctx, r.Targets[0], q.good(mapTablesAge), func() topology.Learnt { return q.now.learns(ctx, r) })
	return l
}

// MapPart is what a window is told of a round while it goes on, and what it is told
// of the devices, some of them at a time: a site's in one piece would hold back
// everything else that is said to it.
type MapPart struct {
	Progress *TopologyProgress   `json:"progress,omitempty"`
	Seen     []topology.Sighting `json:"seen,omitempty"`
	Last     []MapSeen           `json:"last,omitempty"`
}

// mapPartSize is how many devices are told of at once.
const mapPartSize = 50

// TeamMap is a round of a map. A neighbour that is no target is asked only when the
// administrators have allowed it, since it is told the default identifiers, and by
// nobody who is held to some groups.
func (x *Answerer) TeamMap(ctx context.Context, round MapRound, part func(MapPart)) (MapReading, error) {
	t, m := x.t, &x.t.rounds
	d, err := t.a.readSettings()
	if err != nil {
		return MapReading{}, err
	}
	follow, listed := x.mayFollow(), x.seesOf(d)
	refused := map[string]string{}
	round.Devices = slices.DeleteFunc(slices.Clone(round.Devices), func(address string) bool {
		if listed[address] || follow && t.followed(address) {
			return false
		}
		refused[address] = team.NotListed.Error()
		return true
	})
	req, err := t.a.topologyRequest(round.Devices, 0)
	if err != nil {
		return MapReading{}, err
	}
	req.Known = slices.DeleteFunc(req.Known, func(r snmp.SnmpRequest) bool { return !listed[r.Targets[0]] })
	asks := asksOnce{m, asksNow{t.a}, time.Now(), max(round.Oldest, 0)}
	out, err := t.a.mapRound(ctx, round, req, asks, !follow, func(p TopologyProgress) { part(MapPart{Progress: &p}) })
	if err != nil {
		return MapReading{}, err
	}

	m.mu.Lock()
	for _, seen := range out.Seen {
		if !listed[seen.Address] {
			m.led[seen.Address] = true
		}
		if was, ok := m.last[seen.Address]; ok && (out.Tables || seen.IP != was.IP) {
			if was.IP = seen.IP; out.Tables {
				was.Behind, was.Stations = seen.Behind, seen.Stations
			}
			m.last[seen.Address], m.unwritten[seen.Address] = was, true
		}
	}
	var last []MapSeen
	for address, why := range out.Answers {
		if seen, ok := m.last[address]; ok && why != "" {
			last = append(last, seen)
		}
	}
	m.mu.Unlock()
	maps.Copy(out.Answers, refused)

	for some := range slices.Chunk(out.Seen, mapPartSize) {
		part(MapPart{Seen: some})
	}
	for some := range slices.Chunk(last, mapPartSize) {
		part(MapPart{Last: some})
	}
	out.Seen = nil
	return out, nil
}

// mayFollow says that this person's maps may ask neighbours that are no target.
func (x *Answerer) mayFollow() bool { return x.scope() == nil && x.t.settings().Follow }

// followed says that a neighbour of a target led to this address, which answered.
func (t *TeamServer) followed(address string) bool {
	t.rounds.mu.Lock()
	defer t.rounds.mu.Unlock()
	return t.rounds.led[address]
}

// keepRounds writes what the devices said last, from time to time, for those there is
// still a reason to ask.
func (t *TeamServer) keepRounds() {
	d, err := t.a.readSettings()
	if err != nil {
		return
	}
	listed := map[string]bool{}
	for _, x := range readTargetBook(d).List {
		listed[x.Address] = true
	}
	t.rounds.write(t.docs.tabled, listed)
}

// readMap is a round as a window has it from its server.
func (t *teamWindow) readMap(ctx context.Context, round MapRound, progress func(TopologyProgress)) (MapReading, error) {
	var out MapReading
	var mu sync.Mutex
	var seen []topology.Sighting
	var last []MapSeen
	var broken error
	err := t.Call(ctx, func(raw json.RawMessage) {
		var p MapPart
		err := json.Unmarshal(raw, &p)
		mu.Lock()
		broken = errors.Join(broken, err)
		seen, last = append(seen, p.Seen...), append(last, p.Last...)
		mu.Unlock()
		if p.Progress != nil && progress != nil {
			progress(*p.Progress)
		}
	}, "TeamMap", []any{round}, &out)
	mu.Lock()
	defer mu.Unlock()
	if err = errors.Join(err, broken); err != nil {
		return MapReading{}, err
	}
	out.Seen, out.Last = seen, last
	return out, nil
}
