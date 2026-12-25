// Package layers reads what a map draws over its links (design/map-layers.md):
// what a device says of its ports, its VLANs, its spanning tree, its routing, the
// services it asks and the machines it has learnt. It is pure: a layer names the
// columns to walk, and reads what was walked.
package layers

import (
	"slices"
	"strconv"
	"strings"

	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/vpn"
)

// The layers, as a map keeps them.
const (
	VPN     = "vpn"
	Links   = "links"
	Vlans   = "vlans"
	Tree    = "stp"
	Routes  = "routing"
	Served  = "services"
	Plugged = "plugged"
)

// Said is what a device said for each layer, nil for one it was never asked for.
type Said struct {
	VPN      *vpn.Summary  `json:"vpn,omitempty"`
	Ports    *Ports        `json:"ports,omitempty"`
	VLANs    *VLANs        `json:"vlans,omitempty"`
	Tree     *SpanningTree `json:"stp,omitempty"`
	Routing  *Routing      `json:"routing,omitempty"`
	Services *Services     `json:"services,omitempty"`
	Machines *Machines     `json:"machines,omitempty"`
}

// Nothing says that a device was asked for a layer, and has none of its tables.
func (s *Said) Nothing(layer string) bool {
	switch layer {
	case VPN:
		return s.VPN != nil && s.VPN.Family == ""
	case Links:
		return s.Ports != nil && len(s.Ports.Ports) == 0
	case Vlans:
		return s.VLANs != nil && len(s.VLANs.Ports) == 0
	case Tree:
		return s.Tree != nil && s.Tree.Root == ""
	case Routes:
		return s.Routing != nil && len(s.Routing.Sessions)+len(s.Routing.Shared) == 0
	case Served:
		return s.Services != nil && len(s.Services.Asks)+len(s.Services.Gives)+len(s.Services.UDP) == 0
	case Plugged:
		return s.Machines != nil && len(s.Machines.Ports)+len(s.Machines.Held) == 0
	}
	return false
}

// Has says that a device answered for a layer, be it that it has none of it.
func (s *Said) Has(layer string) bool {
	switch layer {
	case VPN:
		return s.VPN != nil
	case Links:
		return s.Ports != nil
	case Vlans:
		return s.VLANs != nil
	case Tree:
		return s.Tree != nil
	case Routes:
		return s.Routing != nil
	case Served:
		return s.Services != nil
	case Plugged:
		return s.Machines != nil
	}
	return false
}

// Take has what was just said replace what was said before; what was not asked
// stays.
func (s *Said) Take(now Said) {
	if now.VPN != nil {
		s.VPN = now.VPN
	}
	if now.Ports != nil {
		s.Ports = now.Ports
	}
	if now.VLANs != nil {
		s.VLANs = now.VLANs
	}
	if now.Tree != nil {
		s.Tree = now.Tree
	}
	if now.Routing != nil {
		s.Routing = now.Routing
	}
	if now.Services != nil {
		s.Services = now.Services
	}
	if now.Machines != nil {
		s.Machines = now.Machines
	}
}

// column calls f for each instance of a column that was walked.
func column(w portmap.Walk, root string, f func(instance string, v any)) {
	for _, p := range w {
		if rest, ok := strings.CutPrefix(strings.TrimPrefix(p.Name, "."), root); ok && len(rest) > 1 && rest[0] == '.' {
			f(rest[1:], p.Value)
		}
	}
}

// numbered is column for one whose instance is a number.
func numbered(w portmap.Walk, root string, f func(index int, v any)) {
	column(w, root, func(instance string, v any) {
		if n, err := strconv.Atoi(instance); err == nil && n > 0 {
			f(n, v)
		}
	})
}

// number is an integer value, 0 for what is none.
func number(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case uint:
		return int(x)
	case uint32:
		return int(x)
	case uint64:
		return int(x)
	}
	return 0
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(strings.Trim(x, "\x00"))
	case []byte:
		return strings.TrimSpace(strings.Trim(string(x), "\x00"))
	}
	return ""
}

// lastArc is the last number of an OID, 0 when there is none.
func lastArc(oid string) int {
	n, _ := strconv.Atoi(oid[strings.LastIndexByte(oid, '.')+1:])
	return n
}

func sorted[V any](m map[int]V) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
