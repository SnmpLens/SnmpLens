package topology

import (
	"cmp"
	"net/netip"
	"slices"
	"strconv"

	"SnmpLens/pkg/layers"
)

// Who exchanges routes with whom, on a map: each router's sessions, joined to the
// device at their other end. BGP's are often with a provider, which is no device
// of the map.

// KindPeer is a router at the other end of a session that is no device of the map.
const KindPeer = "peer"

// Session is what the two ends of a link that is no cable say of the protocol
// they speak to each other.
type Session struct {
	Protocol string
	// AtA and AtB are what the device at each end says, nothing for one that was
	// not asked or does not name the other.
	AtA, AtB []layers.Session
	Is       layers.Standing
	// Disagree says that it is up for one end alone.
	Disagree bool
}

// AddSessions draws the sessions of a map's routers over it. said is what each node
// says of its own, and addresses are those it answers on. heard draws the routers
// that are no device of the map.
func AddSessions(g *Graph, said map[string]*layers.Routing, addresses map[string][]string, heard bool) {
	whose, own, silent := map[netip.Addr][]string{}, map[string][]netip.Addr{}, map[string]bool{}
	known := map[string][]string{} // by what the protocol calls them
	for i := range g.Nodes {
		n := &g.Nodes[i]
		silent[n.ID] = n.Silent
		for _, s := range append(slices.Clone(addresses[n.ID]), n.Address) {
			if a := place(s); a.IsValid() && !slices.Contains(own[n.ID], a) {
				own[n.ID] = append(own[n.ID], a)
				whose[a] = append(whose[a], n.ID)
			}
		}
		if s := said[n.ID]; s != nil && s.Router != "" {
			known[s.Router] = append(known[s.Router], n.ID)
		}
	}
	// Of those that have the address, the one that names this one back: two sites
	// may have the same.
	pick := func(id string, list []string) string {
		list = slices.DeleteFunc(slices.Clone(list), func(o string) bool { return o == id })
		for _, o := range list {
			if s := said[o]; s != nil && slices.ContainsFunc(s.Sessions, func(t layers.Session) bool { return slices.Contains(own[id], t.With.WithZone("")) }) {
				return o
			}
		}
		if len(list) == 0 {
			return ""
		}
		return list[0]
	}
	parts, cables := joined(g.Links), len(g.Links)
	at := map[[3]string]int{}
	for i := range len(g.Nodes) {
		id := g.Nodes[i].ID
		s := said[id]
		if s == nil {
			continue
		}
		for _, t := range s.Sessions {
			if t.Is == layers.SessionAside {
				continue // they exchange nothing, as it should be
			}
			far := pick(id, whose[t.With.WithZone("")])
			if named := known[t.Router]; far == "" && t.Router != "" && len(named) == 1 && named[0] != id {
				far = named[0]
			}
			if far == "" {
				if !heard {
					continue
				}
				n := Node{ID: heardPrefix + t.With.String(), Kind: KindPeer, Name: t.With.String(), Address: t.With.String()}
				if t.Protocol == layers.BGP && t.AS != 0 {
					n.Name = "AS " + strconv.Itoa(t.AS)
				}
				far = n.ID
				if !slices.ContainsFunc(g.Nodes, func(o Node) bool { return o.ID == far }) {
					g.Nodes = append(g.Nodes, n)
				}
			}
			a, b := min(id, far), max(id, far)
			key := [3]string{a, b, t.Protocol}
			j, ok := at[key]
			if !ok {
				j = len(g.Links)
				at[key] = j
				g.Links = append(g.Links, Link{A: a, B: b, Protocol: t.Protocol, Session: &Session{Protocol: t.Protocol}})
			}
			if e := g.Links[j].Session; id == a {
				e.AtA = append(e.AtA, t)
			} else {
				e.AtB = append(e.AtB, t)
			}
		}
	}
	for i := range g.Links[cables:] {
		l := &g.Links[cables+i]
		l.Over = parts.root(l.A) == parts.root(l.B)
		s := l.Session
		l.Both = len(s.AtA) > 0 && len(s.AtB) > 0
		a, b := s.AtA, s.AtB
		// One that no longer answers is not believed when the other does.
		if silent[l.A] && len(b) > 0 && !silent[l.B] {
			a = nil
		} else if silent[l.B] && len(a) > 0 && !silent[l.A] {
			b = nil
		}
		l.Lost = (len(a) == 0 || silent[l.A]) && (len(b) == 0 || silent[l.B])
		up := func(o []layers.Session) bool { return len(o) > 0 && worstOf(o) == layers.SessionUp }
		s.Is = max(worstOf(a), worstOf(b))
		s.Disagree = len(a) > 0 && len(b) > 0 && up(a) != up(b)
	}
}

// worstOf is how the least well of several sessions is.
func worstOf(list []layers.Session) layers.Standing {
	is := layers.SessionUp
	for i := range list {
		is = max(is, list[i].Is)
	}
	return is
}

// Gateway is an address several routers of a map share.
type Gateway struct {
	Protocol string
	Group    int
	Address  netip.Addr
	// Members are those that have it, the one that answers for it first.
	Members []Member
}

// Member is a router that shares an address, and what it says of it.
type Member struct {
	Node string
	layers.Shared
}

// Active are the members that answer for the address: one, as it should be.
func (w *Gateway) Active() int {
	n := 0
	for i := range w.Members {
		if w.Members[i].Role == layers.RoleActive {
			n++
		}
	}
	return n
}

// Alone says that nobody is there to take the address if the one that has it falls:
// what HSRP says of itself, and VRRP cannot know.
func (w *Gateway) Alone() bool {
	return !slices.ContainsFunc(w.Members, func(m Member) bool {
		return m.Role != layers.RoleActive && m.Role != layers.RoleOff || m.Role == layers.RoleActive && !m.Alone
	})
}

// GatewaysOf are the addresses the routers of a map share. Two sites that nothing
// joins may have the same one.
func GatewaysOf(g *Graph, said map[string]*layers.Routing) []Gateway {
	type of struct {
		part string
		at   netip.Addr
	}
	var cables []Link
	for i := range g.Links {
		if g.Links[i].Wired() {
			cables = append(cables, g.Links[i])
		}
	}
	parts, at := joined(cables), map[of]int{}
	var out []Gateway
	for i := range g.Nodes {
		id := g.Nodes[i].ID
		s := said[id]
		if s == nil || g.Nodes[i].Silent {
			continue
		}
		for _, v := range s.Shared {
			k := of{parts.root(id), v.Address}
			j, ok := at[k]
			if !ok {
				j = len(out)
				at[k] = j
				out = append(out, Gateway{Protocol: v.Protocol, Group: v.Group, Address: v.Address})
			}
			out[j].Members = append(out[j].Members, Member{id, v})
		}
	}
	for i := range out {
		slices.SortStableFunc(out[i].Members, func(a, b Member) int {
			rank := func(r layers.Role) int { return cmp.Or(int(r), 99) }
			return cmp.Or(rank(a.Role)-rank(b.Role), b.Priority-a.Priority)
		})
	}
	slices.SortStableFunc(out, func(a, b Gateway) int { return a.Address.Compare(b.Address) })
	return out
}
