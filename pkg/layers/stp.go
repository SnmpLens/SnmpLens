package layers

import (
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/pkg/portmap"
)

// The spanning tree of a switch: which bridge it takes for the root, by which port
// it reaches it, and the ports it keeps closed so that no loop is made. A Cisco
// has a tree for each VLAN: BRIDGE-MIB gives that of VLAN 1, and a table of its
// own what each port is in the tree of every other.

// SpanningTree is what a switch says of it.
type SpanningTree struct {
	// Bridge is the switch's own identifier and Root that of the bridge it takes
	// for the root, as MAC addresses, "" when there is no tree.
	Bridge string `json:"b,omitempty"`
	Root   string `json:"r,omitempty"`
	// Priority is the root's: 32768 is what a switch has when nobody chose.
	Priority int `json:"p,omitempty"`
	// Way is the port it reaches the root by, none on the root itself: an
	// aggregate, then the ports it is made of.
	Way []TreePort `json:"w,omitempty"`
	// Closed are the ports that carry nothing.
	Closed []TreePort `json:"c,omitempty"`
	// Changes is how many times the tree changed, and Changed when it last did.
	Changes int       `json:"n,omitempty"`
	Changed time.Time `json:"t,omitzero"`
}

// TreePort is a port of a tree. VLANs are those it is closed for when it carries
// others, none when it is closed for all.
type TreePort struct {
	Index int    `json:"i"`
	Name  string `json:"n,omitempty"`
	VLANs IDSet  `json:"v,omitempty"`
}

const (
	bridgeAddress  = "1.3.6.1.2.1.17.1.1"
	stpSinceChange = "1.3.6.1.2.1.17.2.3"
	stpChanges     = "1.3.6.1.2.1.17.2.4"
	stpRoot        = "1.3.6.1.2.1.17.2.5"
	stpRootPort    = "1.3.6.1.2.1.17.2.7"
	stpPortState   = "1.3.6.1.2.1.17.2.15.1.3"
	stpxPortRole   = "1.3.6.1.4.1.9.9.82.1.12.2.1.3"
)

// TreeRoots are the columns ReadTree reads.
var TreeRoots = append([]string{ifName, ifDescr, basePortIfIndex, bridgeAddress, stpSinceChange, stpChanges, stpRoot, stpRootPort, stpPortState, stpxPortRole},
	aggregateRoots...)

// What a port is said to be.
const (
	stateBlocking = 2
	roleAlternate = 4
	roleBackup    = 5
)

// ReadTree reads a walk of TreeRoots, now being when it was made.
func ReadTree(w portmap.Walk, now time.Time) *SpanningTree {
	t := &SpanningTree{}
	rootPort, since := 0, 0
	ifIndex, closed := map[int]int{}, map[int]IDSet{}
	open, carried := map[int]bool{}, map[int]int{}
	numbered(w, basePortIfIndex, func(port int, v any) { ifIndex[port] = number(v) })
	for _, p := range w {
		switch strings.TrimPrefix(p.Name, ".") {
		case bridgeAddress + ".0":
			t.Bridge = macOf(p.Value)
		case stpSinceChange + ".0":
			since = number(p.Value) / 100
		case stpChanges + ".0":
			t.Changes = number(p.Value)
		case stpRootPort + ".0":
			rootPort = number(p.Value)
		case stpRoot + ".0":
			// Two octets of priority, then the bridge's address: all of them zero on
			// a switch that has no tree.
			if b, _ := p.Value.([]byte); len(b) == 8 && slices.ContainsFunc(b[2:], func(o byte) bool { return o != 0 }) {
				t.Root, t.Priority = macOf(b[2:]), int(b[0])<<8|int(b[1])
			}
		}
	}
	column(w, stpxPortRole, func(instance string, v any) {
		first, last, _ := strings.Cut(instance, ".")
		vlan, _ := strconv.Atoi(first)
		port, _ := strconv.Atoi(last)
		if vlan <= 0 || vlan > lastVLAN || port <= 0 {
			return
		}
		carried[port]++
		if role := number(v); role == roleAlternate || role == roleBackup {
			closed[port] = append(closed[port], vlan)
		} else {
			open[port] = true
		}
	})
	numbered(w, stpPortState, func(port int, v any) {
		if number(v) == stateBlocking && carried[port] == 0 {
			closed[port] = nil
		}
	})
	if t.Root == "" {
		return &SpanningTree{}
	}

	// Zero changes since it started is no change.
	if t.Changes > 0 {
		t.Changed = now.Add(-time.Duration(since) * time.Second).Truncate(time.Second)
	}
	name := namesOf(w)
	members := map[int][]int{}
	for port, whole := range aggregates(w, func(int) bool { return true }) {
		members[whole] = append(members[whole], port)
	}
	at := func(port int) []TreePort {
		i := ifIndex[port]
		if i == 0 {
			i = port
		}
		// The neighbour of an aggregate is heard on its ports.
		out := []TreePort{{Index: i, Name: name[i]}}
		slices.Sort(members[i])
		for _, m := range members[i] {
			out = append(out, TreePort{Index: m, Name: name[m]})
		}
		return out
	}
	if rootPort > 0 {
		t.Way = at(rootPort)
	}
	for _, port := range sorted(closed) {
		for _, p := range at(port) {
			if len(t.Closed) == maxPorts {
				break
			}
			if open[port] {
				p.VLANs = closed[port]
				slices.Sort(p.VLANs)
			}
			t.Closed = append(t.Closed, p)
		}
	}
	return t
}

// macOf is an address of six octets, "" for what is none.
func macOf(v any) string {
	b, _ := v.([]byte)
	if len(b) != 6 {
		return ""
	}
	return net.HardwareAddr(b).String()
}

// namesOf is what each interface is called.
func namesOf(w portmap.Walk) map[int]string {
	name := map[int]string{}
	numbered(w, ifDescr, func(i int, v any) { name[i] = text(v) })
	numbered(w, ifName, func(i int, v any) {
		if s := text(v); s != "" {
			name[i] = s
		}
	})
	return name
}
