package app

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/topology"
)

// The native window's map that stays (design/live-map.md): whether each device
// answers, its neighbours walked again from time to time, and what is wrong
// with it. TopologyScan is the classic window's, drawn once.

// MapRound is what a round of a map asks.
type MapRound struct {
	Devices []string
	// Links has the neighbours walked too, and those of their neighbours that
	// are Hops away: every one that can be reached, when it is EveryHop.
	Links bool
	Hops  int
	// Tables has the switches' MAC tables read as well, for the devices that no
	// neighbour names: when there are any.
	Tables bool
	// Except are neighbours that did not answer the last time, not to be asked
	// again: each is told a community it may take for an intruder's.
	Except []string
	// Oldest is how old what is given may be, zero for nothing that was read
	// before: a server has read it for another window (teammap.go).
	Oldest time.Duration
}

// EveryHop follows the neighbours as far as they go, within one's own
// networks.
const EveryHop = -1

// MapReading is one round of a map.
type MapReading struct {
	// Answers has every device asked, with "" or why it did not answer.
	Answers map[string]string
	// Seen is what the devices walked said, when the links were read: those
	// chosen, and those their neighbours led to. One that answered and whose
	// walk failed is not in it, and Warnings says so.
	Walked   bool
	Seen     []topology.Sighting
	Warnings []string
	// Tables says that the switches' tables were read, and Seen where they have
	// the devices.
	Tables bool
	// Unanswered are the neighbours followed that did not answer, and why.
	Unanswered map[string]string
	// Last is what a server knows of the devices that do not answer, from when
	// they did.
	Last []MapSeen
}

// MapSeen is what a device said the last time it answered, and when: all that is known of
// the network is a list of those, whatever a map shows of it (outage.go).
type MapSeen struct {
	topology.Sighting
	At time.Time `json:"at"`
	// Said is what it says for the layers it was asked for.
	layers.Said
}

// mapAsks are the questions of a round: whether a device answers, what it says of
// itself and its neighbours, and what it has learnt on its ports.
type mapAsks interface {
	answers(ctx context.Context, r snmp.SnmpRequest) (why string)
	looks(ctx context.Context, r snmp.SnmpRequest) (looked, error)
	learns(ctx context.Context, r snmp.SnmpRequest) topology.Learnt
}

// asksNow asks the device each time.
type asksNow struct{ a *App }

func (q asksNow) answers(ctx context.Context, r snmp.SnmpRequest) string {
	for _, m := range q.a.snmpClient.GetMany(ctx, r.Targets, []string{mapQuestion}, r.Community, r.Version, r.Port, r.Timeout, r.Retries, r.V3) {
		return m.Errors[mapQuestion]
	}
	return ""
}

func (q asksNow) looks(ctx context.Context, r snmp.SnmpRequest) (looked, error) {
	return looking(q.a.walkNeighbours(ctx))(r)
}

func (q asksNow) learns(ctx context.Context, r snmp.SnmpRequest) topology.Learnt {
	// What a device that stops half way has said is still true.
	w, _ := q.a.walkOf(ctx, r, topology.TableRoots)
	return topology.Learn(r.Targets[0], w, q.a.tablesByVLAN(ctx, r, w))
}

// mapAskParallel is how many devices are asked at once whether they answer:
// one question each, where a silent one is waited for.
const mapAskParallel = 32

// A map that stays may be a whole site's: more devices are found by following
// neighbours than on one drawn once, and more of them walked at a time.
const (
	MaxFollowed     = 500
	mapWalkParallel = 16
)

// mapQuestion is sysUpTime, which every agent has.
const mapQuestion = "1.3.6.1.2.1.1.3.0"

// readMap is Lifecycle.ReadMap's, from this computer.
func (a *App) readMap(ctx context.Context, round MapRound, progress func(TopologyProgress)) (MapReading, error) {
	if a.snmpClient == nil {
		return MapReading{}, errors.New("SNMP is not ready")
	}
	req, err := a.topologyRequest(round.Devices, 0)
	if err != nil {
		return MapReading{}, err
	}
	return a.mapRound(ctx, round, req, asksNow{a}, false, progress)
}

// mapRound is a round of the devices req has requests for. known has no neighbour
// followed that is not one of them.
func (a *App) mapRound(ctx context.Context, round MapRound, req TopologyRequest, asks mapAsks, known bool, progress func(TopologyProgress)) (MapReading, error) {
	if progress == nil {
		progress = func(TopologyProgress) {}
	}
	out := MapReading{Answers: whoAnswers(ctx, req.Seeds, asks), Walked: round.Links}
	if err := ctx.Err(); err != nil {
		return MapReading{}, err
	}
	if !round.Links {
		return out, nil
	}
	req.Seeds = slices.DeleteFunc(req.Seeds, func(r snmp.SnmpRequest) bool { return out.Answers[r.Targets[0]] != "" })
	to := reach{hops: min(max(round.Hops, 0), maxTopologyDepth), devices: len(req.Seeds) + MaxFollowed, parallel: mapWalkParallel, except: round.Except, known: known}
	if round.Hops == EveryHop {
		to.hops, to.near = MaxFollowed, true
	}
	var err error
	look := func(r snmp.SnmpRequest) (looked, error) { return asks.looks(ctx, r) }
	if out.Seen, out.Unanswered, out.Warnings, err = crawl(ctx, req, to, look, progress); err != nil {
		return MapReading{}, err
	}
	maps.DeleteFunc(out.Unanswered, func(address, _ string) bool { return slices.Contains(round.Devices, address) })
	out.Warnings = slices.DeleteFunc(out.Warnings, func(w string) bool {
		for address, why := range out.Unanswered {
			if w == address+": "+why {
				return true
			}
		}
		return false
	})
	if round.Tables {
		if out.Tables, err = readTables(ctx, out.Seen, req, asks, progress); err != nil {
			return MapReading{}, err
		}
	}
	// A device asked by its name is on a network all the same.
	var wg sync.WaitGroup
	for i := range out.Seen {
		wg.Go(func() {
			s := &out.Seen[i]
			if ips := a.names.of(ctx, s.Address); literalHost(s.Address) == "" && len(ips) > 0 {
				s.IP = ips[0]
			}
		})
	}
	wg.Wait()
	return out, nil
}

// silentVLANs is how many VLANs in a row a switch may leave unanswered before
// the others are not asked: one that does not answer by VLAN is waited for at
// each of them.
const silentVLANs = 3

// tablesByVLAN reads what a Cisco switch has learnt in each of its other VLANs,
// which it says of one at a time. w is what it said without one.
func (a *App) tablesByVLAN(ctx context.Context, r snmp.SnmpRequest, w portmap.Walk) map[int]portmap.Walk {
	out, silent := map[int]portmap.Walk{}, 0
	vlans := vlansToRead(w)
	for _, vlan := range vlans[:min(len(vlans), maxCiscoVLANs)] {
		if silent == silentVLANs || ctx.Err() != nil {
			break
		}
		silent++
		if in, err := a.walkOf(ctx, inVLAN(r, vlan), portmap.VLANRoots); err == nil {
			out[vlan], silent = in, 0
		}
	}
	return out
}

// readTables finds where the devices nobody names are plugged in, from the
// addresses the switches have learnt, and writes it in what was seen of them.
// Nothing is read when the neighbours join every device already.
func readTables(ctx context.Context, seen []topology.Sighting, req TopologyRequest, asks mapAsks, progress func(TopologyProgress)) (bool, error) {
	g, nodes := topology.Draw(seen)
	if topology.Parts(g) < 2 {
		return false, nil
	}
	ask := map[string]snmp.SnmpRequest{}
	for _, r := range append(slices.Clone(req.Known), req.Seeds...) {
		ask[r.Targets[0]] = r
	}
	var once []int // a device seen at two addresses is asked at one
	for i := range seen {
		if slices.Index(nodes, nodes[i]) == i {
			once = append(once, i)
		}
	}
	learnt := make([]topology.Learnt, len(once))
	var done int
	var mu sync.Mutex
	var wg sync.WaitGroup
	turn := make(chan struct{}, mapWalkParallel)
	progress(TopologyProgress{Pending: len(once), Tables: true})
	for k, i := range once {
		wg.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			address := seen[i].Address
			r, known := ask[address]
			if !known {
				r = req.Template
				r.Targets = []string{address}
			}
			learnt[k] = asks.learns(ctx, r)
			mu.Lock()
			defer mu.Unlock()
			done++
			progress(TopologyProgress{Walked: done, Pending: len(once) - done, Tables: true})
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	where := topology.Locate(learnt, g)
	for k, i := range once {
		seen[i].Stations = learnt[k].Stations
		if b, ok := where[seen[i].Address]; ok {
			seen[i].Behind = &b
		}
	}
	return true, nil
}

// whoAnswers asks each device one question.
func whoAnswers(ctx context.Context, devices []snmp.SnmpRequest, asks mapAsks) map[string]string {
	out := make(map[string]string, len(devices))
	var mu sync.Mutex
	var wg sync.WaitGroup
	turn := make(chan struct{}, mapAskParallel)
	for _, r := range devices {
		wg.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			if ctx.Err() != nil {
				return
			}
			why := asks.answers(ctx, r)
			mu.Lock()
			defer mu.Unlock()
			out[r.Targets[0]] = why
		})
	}
	wg.Wait()
	return out
}

// DeviceAlerts are what is wrong with some devices and nobody acknowledged,
// by the names the devices are given under. A device goes by several: a trap
// comes from any of its addresses, and a reading is of the target as the list
// writes it, whose address is looked for when it is a name.
func (l *Lifecycle) DeviceAlerts(devices map[string][]string) (map[string]storage.SourceAlerts, error) {
	out := map[string]storage.SourceAlerts{}
	if len(devices) == 0 || l.a.host == nil {
		return out, nil
	}
	of := l.a.deviceSources(devices)
	list, err := l.a.host.OpenAlerts(slices.Sorted(maps.Keys(of)))
	if err != nil {
		return nil, err
	}
	for _, s := range list {
		for _, device := range of[s.Source] {
			d := out[device]
			d.Source = device
			d.Total += s.Total
			d.Newest = append(d.Newest, s.Newest...)
			out[device] = d
		}
	}
	for _, d := range out {
		slices.SortFunc(d.Newest, func(a, b storage.Alert) int { return int(b.Event.Seq - a.Event.Seq) })
	}
	return out, nil
}

// deviceSources is every source the devices' events may have, with the devices
// it is one of.
func (a *App) deviceSources(devices map[string][]string) map[string][]string {
	var mu sync.Mutex
	of := map[string][]string{}
	var wg sync.WaitGroup
	for device, names := range devices {
		for _, name := range names {
			wg.Go(func() {
				// Together: a name that does not resolve is waited for.
				also := a.names.of(context.Background(), name)
				mu.Lock()
				defer mu.Unlock()
				for _, s := range append([]string{name}, also...) {
					if s = strings.TrimSpace(s); s != "" && !slices.Contains(of[s], device) {
						of[s] = append(of[s], device)
					}
				}
			})
		}
	}
	wg.Wait()
	return of
}

// AcknowledgeDevice acknowledges the alerts of a device, by the names it goes
// under, up to a time: one that came since has not been read.
func (l *Lifecycle) AcknowledgeDevice(names []string, until string) error {
	of := l.a.deviceSources(map[string][]string{"": names})
	if len(of) == 0 {
		return nil
	}
	return l.a.EventsAckAll(events.Filter{
		Categories: []string{events.CategoryTrap, events.CategoryThreshold},
		Sources:    slices.Sorted(maps.Keys(of)), To: until, UnackedOnly: true,
	})
}
