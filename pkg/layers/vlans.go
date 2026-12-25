package layers

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"SnmpLens/pkg/portmap"
)

// The VLANs of a switch: those it has, and what each of its ports carries. A
// Cisco says it in its own tables, which know what a trunk lets through and which
// VLAN a port is in; the others in Q-BRIDGE-MIB, port by port in a string of bits.

// VLANs is what a switch says of them.
type VLANs struct {
	List  []VLAN     `json:"l,omitempty"`
	Ports []VLANPort `json:"p,omitempty"`
}

type VLAN struct {
	ID   int    `json:"i"`
	Name string `json:"n,omitempty"`
}

// VLANPort is what goes through a port.
type VLANPort struct {
	Index int    `json:"i"`
	Name  string `json:"n,omitempty"`
	// Trunk is a port that tells the VLANs apart by a tag.
	Trunk bool `json:"t,omitempty"`
	// Untagged is the VLAN of what has no tag: the port's own, or a trunk's
	// native one, 0 when there is none.
	Untagged int   `json:"u,omitempty"`
	Tagged   IDSet `json:"g,omitempty"`
	// Voice is the VLAN a telephone there is told to use.
	Voice int `json:"v,omitempty"`
}

// Carries says that a VLAN goes through the port.
func (p *VLANPort) Carries(id int) bool {
	return id != 0 && (p.Untagged == id || p.Voice == id || slices.Contains(p.Tagged, id))
}

// All are the VLANs that go through it, that without a tag first.
func (p *VLANPort) All() []int {
	var out []int
	for _, id := range append([]int{p.Untagged, p.Voice}, p.Tagged...) {
		if id != 0 && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// IDSet is a set of VLANs in order, written as "1-4,10".
type IDSet []int

func (s IDSet) String() string {
	var b strings.Builder
	for i := 0; i < len(s); {
		j := i
		for j+1 < len(s) && s[j+1] == s[j]+1 {
			j++
		}
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(s[i]))
		if j > i {
			b.WriteString("-" + strconv.Itoa(s[j]))
		}
		i = j + 1
	}
	return b.String()
}

func (s IDSet) MarshalJSON() ([]byte, error) { return json.Marshal(s.String()) }

func (s *IDSet) UnmarshalJSON(b []byte) error {
	var words string
	if err := json.Unmarshal(b, &words); err != nil {
		return err
	}
	*s = nil
	for run := range strings.SplitSeq(words, ",") {
		if run == "" {
			continue
		}
		first, last, ranged := strings.Cut(run, "-")
		from, err := strconv.Atoi(first)
		to := from
		if ranged && err == nil {
			to, err = strconv.Atoi(last)
		}
		if err != nil || from < 0 || to > lastVLAN || to < from {
			return fmt.Errorf("%q is no set of VLANs", words)
		}
		for id := from; id <= to; id++ {
			*s = append(*s, id)
		}
	}
	return nil
}

const lastVLAN = 4094

const (
	basePortIfIndex  = "1.3.6.1.2.1.17.1.4.1.2"
	qCurrentEgress   = "1.3.6.1.2.1.17.7.1.4.2.1.4"
	qCurrentUntagged = "1.3.6.1.2.1.17.7.1.4.2.1.5"
	qStaticName      = "1.3.6.1.2.1.17.7.1.4.3.1.1"
	qStaticEgress    = "1.3.6.1.2.1.17.7.1.4.3.1.2"
	qStaticUntagged  = "1.3.6.1.2.1.17.7.1.4.3.1.4"
	qPVID            = "1.3.6.1.2.1.17.7.1.4.5.1.1"
	vtpState         = "1.3.6.1.4.1.9.9.46.1.3.1.1.2"
	vtpName          = "1.3.6.1.4.1.9.9.46.1.3.1.1.4"
	trunkAllowed     = "1.3.6.1.4.1.9.9.46.1.6.1.1.4"
	trunkNative      = "1.3.6.1.4.1.9.9.46.1.6.1.1.5"
	trunkStatus      = "1.3.6.1.4.1.9.9.46.1.6.1.1.14"
	trunkAllowed2k   = "1.3.6.1.4.1.9.9.46.1.6.1.1.17"
	trunkAllowed3k   = "1.3.6.1.4.1.9.9.46.1.6.1.1.18"
	trunkAllowed4k   = "1.3.6.1.4.1.9.9.46.1.6.1.1.19"
	memberVLAN       = "1.3.6.1.4.1.9.9.68.1.2.2.1.2"
	voiceVLAN        = "1.3.6.1.4.1.9.9.68.1.5.1.1.1"
)

// VLANRoots are the columns ReadVLANs reads.
var VLANRoots = append([]string{ifName, ifDescr, basePortIfIndex, qCurrentEgress, qCurrentUntagged, qStaticName, qStaticEgress, qStaticUntagged, qPVID,
	vtpState, vtpName, trunkAllowed, trunkNative, trunkStatus, trunkAllowed2k, trunkAllowed3k, trunkAllowed4k, memberVLAN, voiceVLAN}, aggregateRoots...)

// ReadVLANs reads a walk of VLANRoots.
func ReadVLANs(w portmap.Walk) *VLANs {
	names, ports := ciscoVLANs(w)
	if len(ports) == 0 {
		names, ports = bridgeVLANs(w)
	}
	// What an aggregate carries, each of its ports does, and the neighbour is
	// heard on one of those.
	for port, whole := range aggregates(w, func(int) bool { return true }) {
		if of := ports[whole]; of != nil {
			own := *of
			own.Index, ports[port] = port, &own
		}
	}
	name := map[int]string{}
	numbered(w, ifDescr, func(i int, v any) { name[i] = text(v) })
	numbered(w, ifName, func(i int, v any) {
		if s := text(v); s != "" {
			name[i] = s
		}
	})
	out := &VLANs{}
	for _, i := range sorted(ports) {
		if p := ports[i]; len(out.Ports) < maxPorts && (p.Untagged != 0 || len(p.Tagged) > 0) {
			p.Name = name[i]
			out.Ports = append(out.Ports, *p)
		}
	}
	for _, id := range sorted(names) {
		out.List = append(out.List, VLAN{ID: id, Name: names[id]})
	}
	return out
}

// ciscoVLANs reads CISCO-VTP-MIB and CISCO-VLAN-MEMBERSHIP-MIB. A trunk that lets
// everything through carries the VLANs the switch has, and no other.
func ciscoVLANs(w portmap.Walk) (names map[int]string, ports map[int]*VLANPort) {
	names, ports = map[int]string{}, map[int]*VLANPort{}
	column(w, vtpState, func(instance string, v any) {
		// 1002 to 1005 are there since the token ring, and carry nothing.
		if id := lastArc(instance); id > 0 && id <= lastVLAN && (id < 1002 || id > 1005) && number(v) == 1 {
			names[id] = ""
		}
	})
	column(w, vtpName, func(instance string, v any) {
		if _, has := names[lastArc(instance)]; has {
			names[lastArc(instance)] = text(v)
		}
	})
	numbered(w, trunkStatus, func(i int, v any) {
		if number(v) == 1 {
			ports[i] = &VLANPort{Index: i, Trunk: true}
		}
	})
	numbered(w, trunkNative, func(i int, v any) {
		if p := ports[i]; p != nil {
			p.Untagged = number(v)
		}
	})
	for k, root := range []string{trunkAllowed, trunkAllowed2k, trunkAllowed3k, trunkAllowed4k} {
		numbered(w, root, func(i int, v any) {
			if p := ports[i]; p != nil {
				bits(v, func(n int) {
					if _, has := names[1024*k+n]; has {
						p.Tagged = append(p.Tagged, 1024*k+n)
					}
				})
			}
		})
	}
	for _, p := range ports {
		slices.Sort(p.Tagged)
		if n := slices.Index(p.Tagged, p.Untagged); n >= 0 {
			p.Tagged = slices.Delete(p.Tagged, n, n+1)
		} else {
			p.Untagged = 0 // the native VLAN is not let through
		}
	}
	numbered(w, memberVLAN, func(i int, v any) {
		if id := number(v); ports[i] == nil && id > 0 {
			ports[i] = &VLANPort{Index: i, Untagged: id}
		}
	})
	numbered(w, voiceVLAN, func(i int, v any) {
		if p, id := ports[i], number(v); p != nil && !p.Trunk && id > 0 && id <= lastVLAN {
			p.Voice = id
		}
	})
	return names, ports
}

// bridgeVLANs reads Q-BRIDGE-MIB: what each VLAN goes out of now, or what it was
// told to when the switch does not say more.
func bridgeVLANs(w portmap.Walk) (names map[int]string, ports map[int]*VLANPort) {
	names, ports = map[int]string{}, map[int]*VLANPort{}
	ifIndex, pvid := map[int]int{}, map[int]int{}
	numbered(w, basePortIfIndex, func(port int, v any) { ifIndex[port] = number(v) })
	numbered(w, qPVID, func(port int, v any) { pvid[port] = number(v) })
	of := func(root string) (map[int][]int, bool) {
		out := map[int][]int{}
		column(w, root, func(instance string, v any) {
			id := lastArc(instance)
			if id <= 0 || id > lastVLAN {
				return
			}
			if _, has := names[id]; !has {
				names[id] = ""
			}
			bits(v, func(n int) { out[id] = append(out[id], n+1) })
		})
		return out, len(out) > 0
	}
	egress, now := of(qCurrentEgress)
	untagged, _ := of(qCurrentUntagged)
	if !now {
		egress, _ = of(qStaticEgress)
		untagged, _ = of(qStaticUntagged)
	}
	column(w, qStaticName, func(instance string, v any) {
		if id := lastArc(instance); id > 0 && id <= lastVLAN {
			names[id] = text(v)
		}
	})
	for _, id := range sorted(egress) {
		for _, port := range egress[id] {
			i := ifIndex[port]
			if i == 0 {
				if len(ifIndex) > 0 {
					continue
				}
				i = port
			}
			p := ports[i]
			if p == nil {
				p = &VLANPort{Index: i}
				ports[i] = p
			}
			switch {
			case !slices.Contains(untagged[id], port):
				p.Tagged, p.Trunk = append(p.Tagged, id), true
			case p.Untagged == 0 || pvid[port] == id:
				p.Untagged = id
			}
		}
	}
	return names, ports
}

// bits calls f with the place of each bit of a string of them, the first of an
// octet being its highest.
func bits(v any, f func(n int)) {
	b, _ := v.([]byte)
	for i, octet := range b {
		for k := range 8 {
			if octet&(0x80>>k) != 0 {
				f(8*i + k)
			}
		}
	}
}
