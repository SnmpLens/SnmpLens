package app

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"net/netip"
	"slices"
	"sync"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/topology"
)

// What stops with some devices (design/outage.md). It is worked out of what every device of the
// maps last said, here or on a server, and never of what a map shows: this is the one place it
// is asked of, by the form of a maintenance, by the map and by an agent.

// Outage is what stops while some devices do, as far as the network is known.
type Outage struct {
	// Mapped is false when nothing was ever read of the network: the rest is then empty.
	Mapped bool `json:"mapped"`
	// Stopped are the devices asked about that are known, and Unknown the addresses of the
	// others.
	Stopped []OutageDevice `json:"stopped"`
	Unknown []string       `json:"unknown,omitempty"`
	// Cut are those nothing reaches any longer, a part of the network after the other.
	Cut []OutageDevice `json:"cut"`
	// Near are the targets that stay, or are cut off, and have ports that go down.
	Near []maintenance.Near `json:"near,omitempty"`
	// Apart is how many devices no link known joins to those stopped: whether they depend on
	// them is not known.
	Apart int `json:"apart,omitempty"`
	// Others is how many devices that are cut off whoever asks does not see.
	Others int `json:"others,omitempty"`
	// At is when the oldest of what is known of those stopped was read.
	At time.Time `json:"at,omitzero"`
}

// Sure says that all that would stop with them is known: nothing else does when nothing is cut.
func (o *Outage) Sure() bool {
	return o.Mapped && len(o.Unknown) == 0 && o.Apart == 0 && !slices.ContainsFunc(o.Stopped, func(d OutageDevice) bool { return d.Alone })
}

// OutageDevice is a device of an outage.
type OutageDevice struct {
	// Addresses are those it is a target by: none when it is only heard of, and two when it
	// was added twice.
	Addresses []string `json:"addresses,omitempty"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind,omitempty"`
	// Core is one the network goes through.
	Core bool `json:"core,omitempty"`
	// Alone is one that is stopped and that nothing known is joined to.
	Alone bool `json:"alone,omitempty"`
	// Part is the part it is cut off in, from 1, and Singly says that it would be at one time
	// or another were those stopped taken one after the other.
	Part   int  `json:"part,omitempty"`
	Singly bool `json:"singly,omitempty"`
}

// remembered is what every device of the maps last said, and the network that makes.
type remembered struct {
	said map[string]MapSeen
	*topology.Remembered
}

func rememberedOf(said map[string]MapSeen) *remembered {
	n := &remembered{said: said}
	var seen []topology.Sighting
	var of []layers.Said
	for _, address := range slices.Sorted(maps.Keys(said)) {
		s := said[address]
		s.Address = address
		seen, of = append(seen, s.Sighting), append(of, s.Said)
	}
	n.Remembered = topology.Remember(seen, of)
	return n
}

// knownNetwork keeps the network of this computer's maps until they say something else.
type knownNetwork struct {
	mu   sync.Mutex
	text string
	of   *remembered
}

// remembered is the network of the maps of this computer. It reads megabytes: never in a frame.
func (a *App) remembered() *remembered {
	text, _, _ := a.documents().get(mapSeenKey)
	a.known.mu.Lock()
	defer a.known.mu.Unlock()
	if a.known.of == nil || a.known.text != text {
		said := map[string]MapSeen{}
		if text != "" && json.Unmarshal([]byte(text), &said) != nil {
			said = map[string]MapSeen{} // one that cannot be read knows nothing
		}
		a.known.text, a.known.of = text, rememberedOf(said)
	}
	return a.known.of
}

// without is what stops with the devices at these addresses, asked from others. sees says which
// targets whoever asks is told of, nil for all.
func (n *remembered) without(addresses []string, from []netip.Addr, book *TargetBook, sees func(address string) bool) Outage {
	out := Outage{Mapped: len(n.said) > 0, Stopped: []OutageDevice{}, Cut: []OutageDevice{}}
	if !out.Mapped {
		return out
	}
	o := n.Outage(addresses, from)
	out.Unknown, out.Apart = o.Unknown, o.Apart
	core := topology.Core(&n.Graph)
	nodes := map[string]*topology.Node{}
	for i := range n.Graph.Nodes {
		nodes[n.Graph.Nodes[i].ID] = &n.Graph.Nodes[i]
	}
	device := func(id string) OutageDevice {
		d := OutageDevice{Name: nodes[id].Name, Kind: nodes[id].Kind, Core: core[id]}
		at := n.Asked[id]
		if len(at) == 0 { // a target that never answered, and that its neighbours name
			at = []string{nodes[id].Address}
		}
		for _, address := range at {
			if at := book.index(address); at >= 0 && (sees == nil || sees(address)) {
				if d.Addresses = append(d.Addresses, address); len(d.Addresses) == 1 {
					d.Name = cmp.Or(book.List[at].Label, d.Name)
				}
			}
		}
		return d
	}
	for _, id := range o.Stopped {
		d := device(id)
		d.Alone = slices.Contains(o.Alone, id)
		out.Stopped = append(out.Stopped, d)
		for _, address := range n.Asked[id] {
			if at := n.said[address].At; !at.IsZero() && (out.At.IsZero() || at.Before(out.At)) {
				out.At = at
			}
		}
	}
	for i, part := range o.Cut {
		for _, id := range part {
			d := device(id)
			if d.Part, d.Singly = i+1, slices.Contains(o.Singly, id); sees != nil && len(d.Addresses) == 0 {
				out.Others++
				continue
			}
			out.Cut = append(out.Cut, d)
		}
	}
	out.Near = n.near(o.Ports, book)
	if sees != nil {
		out.Near = slices.DeleteFunc(out.Near, func(n maintenance.Near) bool { return !sees(n.Address) })
	}
	return out
}

// near are the targets some ports are of, each with its own.
func (n *remembered) near(ports []topology.Port, book *TargetBook) (out []maintenance.Near) {
	for _, p := range ports {
		if p.Index <= 0 {
			continue // which one it is was never said
		}
		for _, address := range n.Asked[p.Node] {
			t := book.index(address)
			if t < 0 {
				continue
			}
			i := slices.IndexFunc(out, func(n maintenance.Near) bool { return n.Address == address })
			if i < 0 {
				i = len(out)
				out = append(out, maintenance.Near{Address: address, Name: book.List[t].Label})
			}
			out[i].Ports = append(out[i].Ports, p.Index)
		}
	}
	for i := range out {
		slices.Sort(out[i].Ports)
		out[i].Ports = slices.Compact(out[i].Ports)
	}
	return out
}

// Outage is what stops while some devices do. It is asked of wherever the network is read from,
// and takes a moment: never in a frame.
func (l *Lifecycle) Outage(ctx context.Context, addresses []string) (Outage, error) {
	return l.a.place().outage(ctx, addresses)
}

func (h here) outage(_ context.Context, addresses []string) (Outage, error) {
	return h.a.remembered().without(addresses, h.addresses(), h.a.targetBook(), nil), nil
}

// --- On a server ---

// remembered is the network of the maps of the team.
func (m *mapRounds) remembered() *remembered {
	m.mu.Lock()
	said := maps.Clone(m.last)
	m.mu.Unlock()
	return rememberedOf(said)
}

// maxStopped is how many devices may be asked about at once.
const maxStopped = maintenance.MostDevices

// TeamOutage is Lifecycle.Outage's, of the targets this person sees: of the others that are cut
// off, how many there are.
func (x *Answerer) TeamOutage(addresses []string) (Outage, error) {
	if len(addresses) > maxStopped {
		return Outage{}, errAskedMuch
	}
	d, err := x.t.a.readSettings()
	if err != nil {
		return Outage{}, err
	}
	var sees func(string) bool
	if x.scope() != nil {
		theirs := x.seesOf(d)
		sees = func(address string) bool { return theirs[address] }
		if slices.ContainsFunc(addresses, func(address string) bool { return !theirs[address] }) {
			return Outage{}, team.NotYours
		}
	}
	return x.t.rounds.remembered().without(addresses, here{x.t.a}.addresses(), readTargetBook(d), sees), nil
}

func (t *teamWindow) outage(ctx context.Context, addresses []string) (Outage, error) {
	var out Outage
	if !t.keeps(sharesOutage) {
		return out, team.Earlier
	}
	err := t.Call(ctx, nil, "TeamOutage", []any{addresses}, &out)
	return out, err
}
