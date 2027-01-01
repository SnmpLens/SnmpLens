package topology

import (
	"cmp"
	"slices"
)

// What a network stands on, and what stops with one of its devices.

// FarEnd says that a node is what a tunnel or a session leads to, or a server that
// others ask, and no device of the map.
func FarEnd(kind string) bool {
	switch kind {
	case KindPeer, KindGateway, KindClients, KindGateways, KindServer, KindSelf:
		return true
	}
	return false
}

// Core are the devices a network stands on: what says it is a switch or a
// router, and what says nothing and has several others on it.
func Core(g *Graph) map[string]bool {
	const several = 3
	beside := map[string]map[string]bool{}
	see := func(a, b string) {
		if beside[a] == nil {
			beside[a] = map[string]bool{}
		}
		beside[a][b] = true
	}
	for _, l := range g.Links {
		if l.A != l.B && l.Wired() {
			see(l.A, l.B)
			see(l.B, l.A)
		}
	}
	out := map[string]bool{}
	for _, n := range g.Nodes {
		switch n.Kind {
		case "switch", "router":
			out[n.ID] = true
		case "":
			if len(beside[n.ID]) >= several {
				out[n.ID] = true
			}
		}
	}
	return out
}

// WeakPoint is a device something depends on: how many devices are cut off when
// it stops, and how many of them are switches or routers.
type WeakPoint struct {
	ID        string
	Cut, Core int
}

// Cuts works out what is cut off when a device stops: what no link leads to
// any more, seen from the largest part of what is left.
type Cuts struct {
	ids  []string
	at   map[string]int
	near [][]int
	seen []int // the last round each was reached in
	turn int
}

// CutsOf reads the ways there are through a map.
func CutsOf(g *Graph) *Cuts {
	c := &Cuts{at: make(map[string]int, len(g.Nodes)), near: make([][]int, len(g.Nodes)), seen: make([]int, len(g.Nodes))}
	for i, n := range g.Nodes {
		c.ids = append(c.ids, n.ID)
		c.at[n.ID] = i
	}
	for _, l := range g.Links {
		a, okA := c.at[l.A]
		b, okB := c.at[l.B]
		if okA && okB && a != b && l.Passable() {
			c.near[a], c.near[b] = append(c.near[a], b), append(c.near[b], a)
		}
	}
	return c
}

// Without are the devices cut off when one stops.
func (c *Cuts) Without(id string) []string {
	at, ok := c.at[id]
	if !ok {
		return nil
	}
	c.turn++
	c.seen[at] = c.turn
	var parts [][]int
	largest := 0
	for _, from := range c.near[at] {
		if c.seen[from] == c.turn {
			continue
		}
		c.seen[from] = c.turn
		part := []int{from}
		for i := 0; i < len(part); i++ {
			for _, o := range c.near[part[i]] {
				if c.seen[o] != c.turn {
					c.seen[o] = c.turn
					part = append(part, o)
				}
			}
		}
		if parts = append(parts, part); len(part) > len(parts[largest]) {
			largest = len(parts) - 1
		}
	}
	var out []string
	for i, part := range parts {
		if i == largest {
			continue
		}
		for _, o := range part {
			out = append(out, c.ids[o])
		}
	}
	return out
}

// WeakPoints are the devices of a map something depends on, the one that cuts off
// the most first. What a tunnel or a session leads to is none of them: it is somebody
// else's, whatever goes through it.
func WeakPoints(g *Graph, core map[string]bool) []WeakPoint {
	c := CutsOf(g)
	far := map[string]bool{}
	for i := range g.Nodes {
		far[g.Nodes[i].ID] = FarEnd(g.Nodes[i].Kind)
	}
	var out []WeakPoint
	for _, id := range c.ids {
		if far[id] {
			continue
		}
		w := WeakPoint{ID: id}
		for _, o := range c.Without(id) {
			if far[o] {
				continue // no device of the map
			}
			if w.Cut++; core[o] {
				w.Core++
			}
		}
		if w.Cut > 0 {
			out = append(out, w)
		}
	}
	slices.SortStableFunc(out, func(a, b WeakPoint) int { return cmp.Or(b.Cut-a.Cut, b.Core-a.Core) })
	return out
}
