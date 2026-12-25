package topology

import (
	"maps"
	"slices"

	"SnmpLens/pkg/layers"
)

// VLANs is what goes through a link, from what the ports at its ends say.
type VLANs struct {
	// AtA and AtB are the ports, nil for an end that does not say.
	AtA, AtB *layers.VLANPort
	// Trunk says that they are told apart by a tag. IDs are those that go through
	// it, that without a tag first.
	Trunk bool
	IDs   []int
	// Cut are those both devices have and one end alone lets through.
	Cut []int
	// NativeDiffers is a trunk whose ends do not put what has no tag in the same
	// VLAN: two VLANs are one there. Renamed is the same between two ports that
	// are each of one VLAN, which works: a switch left on its VLAN 1 behind a port
	// of another.
	NativeDiffers, Renamed bool
}

// Bad says that something is lost on it, or goes where it should not.
func (v *VLANs) Bad() bool { return len(v.Cut) > 0 || v.NativeDiffers }

// Has says that a VLAN goes through the link.
func (v *VLANs) Has(id int) bool { return slices.Contains(v.IDs, id) }

// AddVLANs says what goes through the links of a map. said is what each node says
// of its VLANs.
func AddVLANs(g *Graph, said map[string]*layers.VLANs) {
	at, has := map[string]*endsAt[layers.VLANPort]{}, map[string]map[int]bool{}
	for id, s := range said {
		at[id], has[id] = endsOf(s.Ports, func(p *layers.VLANPort) (int, string) { return p.Index, p.Name }), map[int]bool{}
		for _, v := range s.List {
			has[id][v.ID] = true
		}
	}
	for i := range g.Links {
		l := &g.Links[i]
		if !l.Wired() {
			continue
		}
		a, b := at[l.A].port(l.AIndex, l.APort), at[l.B].port(l.BIndex, l.BPort)
		if a == nil && b == nil {
			continue
		}
		v := &VLANs{AtA: a, AtB: b, Trunk: a != nil && a.Trunk || b != nil && b.Trunk}
		l.VLANs = v
		if a == nil || b == nil {
			one := a
			if a == nil {
				one = b
			}
			v.IDs = one.All()
			continue
		}
		differ := a.Untagged != 0 && b.Untagged != 0 && a.Untagged != b.Untagged
		v.NativeDiffers, v.Renamed = differ && v.Trunk, differ && !v.Trunk
		for _, id := range append(a.All(), b.All()...) {
			switch untagged := id == a.Untagged || id == b.Untagged; {
			case slices.Contains(v.IDs, id):
			case a.Carries(id) && b.Carries(id), differ && untagged:
				v.IDs = append(v.IDs, id)
			case has[l.A][id] && has[l.B][id] && !slices.Contains(v.Cut, id):
				v.Cut = append(v.Cut, id)
			}
		}
		slices.Sort(v.Cut)
	}
}

// VLANUse is a VLAN of a map: what it is called, where it is and where it goes.
type VLANUse struct {
	ID    int
	Names []string
	// Nodes are the switches that have it and what is plugged into a port of it,
	// Links the places in the graph of the links it goes through.
	Nodes map[string]bool
	Links []int
	// Parts is how many pieces it is in, one not reaching the other: where they
	// are of one site, it stops somewhere between them.
	Parts int
	// Cut is how many links stop it.
	Cut int
}

// VLANsOf are the VLANs of a map AddVLANs has been over, in order.
func VLANsOf(g *Graph, said map[string]*layers.VLANs) []VLANUse {
	all := map[int]*VLANUse{}
	of := func(id int) *VLANUse {
		if all[id] == nil {
			all[id] = &VLANUse{ID: id, Nodes: map[string]bool{}}
		}
		return all[id]
	}
	for _, node := range slices.Sorted(maps.Keys(said)) {
		for _, v := range said[node].List {
			u := of(v.ID)
			if u.Nodes[node] = true; v.Name != "" && !slices.Contains(u.Names, v.Name) {
				u.Names = append(u.Names, v.Name)
			}
		}
	}
	for i := range g.Links {
		l := &g.Links[i]
		if l.VLANs == nil || l.Lost {
			continue
		}
		for _, id := range l.VLANs.IDs {
			u := of(id)
			u.Links = append(u.Links, i)
			for _, end := range []string{l.A, l.B} {
				// A switch says for itself which VLANs it has.
				if said[end] == nil || len(said[end].List) == 0 {
					u.Nodes[end] = true
				}
			}
		}
		for _, id := range l.VLANs.Cut {
			of(id).Cut++
		}
	}
	out := make([]VLANUse, 0, len(all))
	for _, id := range slices.Sorted(maps.Keys(all)) {
		u := all[id]
		u.Parts = partsOf(u.Nodes, func(join func(a, b string)) {
			for _, i := range u.Links {
				join(g.Links[i].A, g.Links[i].B)
			}
		})
		out = append(out, *u)
	}
	return out
}

// partsOf is how many pieces nodes are in, joined two by two.
func partsOf(nodes map[string]bool, each func(join func(a, b string))) int {
	up := make(map[string]string, len(nodes))
	for id := range nodes {
		up[id] = id
	}
	var top func(id string) string
	top = func(id string) string {
		for up[id] != id {
			up[id] = up[up[id]]
			id = up[id]
		}
		return id
	}
	parts := len(nodes)
	each(func(a, b string) {
		if up[a] == "" || up[b] == "" {
			return
		}
		if a, b = top(a), top(b); a != b {
			up[a] = b
			parts--
		}
	})
	return parts
}
