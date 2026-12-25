// Package vpn reads what a device says of its IKE and IPsec security
// associations. No standard MIB has them, so each make is read from its own
// (sources.go). It is pure: internal/app walks the device (design/vpn.md).
package vpn

import (
	"cmp"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"SnmpLens/pkg/netaddr"
)

// Kind is what a row is about, which is also what its figures are the figures
// of.
type Kind int

const (
	IKE    Kind = iota // an IKE SA, phase 1: the two ends, and how they agree on keys
	Tunnel             // an IPsec tunnel, phase 2: what may go through it, both ways together
	SA                 // one IPsec SA: one way of a tunnel, under its SPI
)

// State is what a status means, for those whose meaning is known.
type State int

const (
	NotSaid State = iota
	Up
	Down
	Expiring // an SA whose successor is there
)

// Way is the way an SA is of.
type Way int

const (
	Inbound  Way = 1
	Outbound Way = 2
)

// Word is a value of an enumeration: the number the device sent, and the name
// its MIB has for it, "" when it has none.
type Word struct {
	N     int64
	Name  string
	Given bool
}

// String is the word as MIB browsers write it, active(1), or the number alone.
func (w Word) String() string {
	switch {
	case !w.Given:
		return ""
	case w.Name == "":
		return strconv.FormatInt(w.N, 10)
	}
	return w.Name + "(" + strconv.FormatInt(w.N, 10) + ")"
}

// Range is one side of a selector: the addresses between two, both included.
type Range struct {
	From netip.Addr `json:"from,omitzero"`
	To   netip.Addr `json:"to,omitzero"`
}

// Prefix is the network the range is, when it is one.
func (r Range) Prefix() (netip.Prefix, bool) {
	if !r.From.IsValid() || r.From.BitLen() != r.To.BitLen() {
		return netip.Prefix{}, false
	}
	for bits := range r.From.BitLen() + 1 {
		if p := netip.PrefixFrom(r.From, bits); p.Masked() == p && netaddr.LastOf(p) == r.To {
			return p, true
		}
	}
	return netip.Prefix{}, false
}

// Holds says that an address is in the range.
func (r Range) Holds(a netip.Addr) bool {
	return r.From.IsValid() && r.To.IsValid() && a.BitLen() == r.From.BitLen() && r.From.Compare(a) <= 0 && a.Compare(r.To) <= 0
}

// String is the range as short as it can be written: an address, a network, or
// its two ends.
func (r Range) String() string {
	switch p, ok := r.Prefix(); {
	case !r.From.IsValid():
		return ""
	case r.From == r.To:
		return r.From.String()
	case ok:
		return p.String()
	}
	return r.From.String() + "-" + r.To.String()
}

// Selector is a pair of networks a tunnel carries the traffic of. Protocol and
// the ports are 0 for any.
type Selector struct {
	Local      Range `json:"local,omitzero"`
	Remote     Range `json:"remote,omitzero"`
	Protocol   int   `json:"protocol,omitempty"`
	LocalPort  int   `json:"localPort,omitempty"`
	RemotePort int   `json:"remotePort,omitempty"`
}

// All says that a range is every address there is.
func (r Range) All() bool {
	p, ok := r.Prefix()
	return ok && p.Bits() == 0
}

// Fact is one more thing the MIB has about a row, Given saying whether the
// device gave it: what it kept to itself is said to be missing, and is no zero.
type Fact struct {
	What  What
	N     uint64
	Text  string
	Given bool
}

// Entry is a row of one of the tables.
type Entry struct {
	Kind Kind
	// Key tells the row from the others of its device, and Parent is that of the
	// one it belongs to, "" when the device gives none.
	Key, Parent string
	// ID is the row's index as the device numbers it, and ParentID the one it
	// says it belongs to: that one may be gone, or never have been read.
	ID, ParentID string
	// Name and Part are the names it is configured under, phase 1's and phase
	// 2's, where the device gives them.
	Name, Part string
	// Dialup is a tunnel somebody opened to the device, and not one of its own.
	Dialup                bool
	Local, Remote         netip.Addr
	LocalPort, RemotePort int
	// RemoteName is the identity the other end gave, when it is no address.
	RemoteName string
	Selectors  []Selector
	// Way, SPI and Protocol are an SA's.
	Way      Way
	SPI      uint32
	Protocol Word
	State    State
	Status   Word
	// Active is for how long it has been there, in seconds, -1 when it is not
	// said.
	Active int64
	// In and Out are the octets it carried, nil when they are not given. They are
	// the row's own: a tunnel's are never given to its SAs.
	In, Out *uint64
	Facts   []Fact
}

// Table is what a device said, as far as it was read.
type Table struct {
	// Entries are its rows, each under the one it belongs to once Arrange was
	// called.
	Entries []Entry
	// From are the tables that held them.
	From []string
	// Family is whose MIB the device answers with, "" when it has none of those
	// read. With one and no row, its tables are empty, which is another thing.
	Family string
	// Unread is how many rows said nothing that could be read.
	Unread int
	// More is a table longer than what is read of one.
	More bool
	// Addresses are the device's own.
	Addresses []netip.Addr

	vdoms map[int64]string
	at    map[string]int
}

// Count is how many rows there are of a kind, and how many of them are down.
func (t *Table) Count(k Kind) (n, down int) {
	for _, e := range t.Entries {
		if e.Kind == k {
			n++
			if e.State == Down {
				down++
			}
		}
	}
	return n, down
}

func (t *Table) add(e Entry) {
	if t.at == nil {
		t.at = map[string]int{}
	}
	t.at[e.Key] = len(t.Entries)
	t.Entries = append(t.Entries, e)
}

// Entry is the row of a key, nil when there is none.
func (t *Table) Entry(key string) *Entry {
	if i, ok := t.at[key]; ok {
		return &t.Entries[i]
	}
	return nil
}

// Children are the rows that belong to one, in the table's order.
func (t *Table) Children(key string) []*Entry {
	var out []*Entry
	for i := range t.Entries {
		if t.Entries[i].Parent == key {
			out = append(out, &t.Entries[i])
		}
	}
	return out
}

// Arrange puts each row under the one it belongs to, those of one parent in the
// order of their index, the tunnels dialled in last, and names the virtual
// domains. What belongs to a row
// that is not there keeps its ParentID and comes after the others of its kind.
func (t *Table) Arrange() {
	t.index()
	under := map[string][]int{}
	for i := range t.Entries {
		e := &t.Entries[i]
		if e.Parent != "" && t.Entry(e.Parent) == nil {
			e.Parent = ""
		}
		under[e.Parent] = append(under[e.Parent], i)
		for j := range e.Facts {
			if f := &e.Facts[j]; f.What == Domain && f.Given {
				f.Text = cmp.Or(t.vdoms[int64(f.N)], strconv.FormatUint(f.N, 10))
			}
		}
	}
	out := make([]Entry, 0, len(t.Entries))
	var put func(parent string)
	put = func(parent string) {
		rows := under[parent]
		slices.SortStableFunc(rows, func(a, b int) int {
			x, y := &t.Entries[a], &t.Entries[b]
			return cmp.Or(cmp.Compare(x.Kind, y.Kind), later(x.Dialup, y.Dialup), compareIDs(x.ID, y.ID))
		})
		for _, i := range rows {
			out = append(out, t.Entries[i])
			if e := &t.Entries[i]; e.Kind != SA {
				put(e.Key)
			}
		}
	}
	put("")
	t.Entries = out
	t.index()
}

// later puts what is on the first side after what is not.
func later(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// index finds the rows by their key.
func (t *Table) index() {
	t.at = make(map[string]int, len(t.Entries))
	for i := range t.Entries {
		t.at[t.Entries[i].Key] = i
	}
}

// Level is how deep a row is under those it belongs to: 0 for one that belongs
// to none.
func (t *Table) Level(e *Entry) int {
	n := 0
	for p := t.Entry(e.Parent); p != nil && n < int(SA); p = t.Entry(p.Parent) {
		n++
	}
	return n
}

// Find is the rows an address concerns, by their key: the tunnels whose
// networks hold it, the ends it is the address of, and what belongs to each or
// each belongs to.
func (t *Table) Find(a netip.Addr) map[string]bool {
	a = a.Unmap().WithZone("")
	found := map[string]bool{}
	for i := range t.Entries {
		e := &t.Entries[i]
		if e.Local != a && e.Remote != a && !slices.ContainsFunc(e.Selectors, func(s Selector) bool { return s.Local.Holds(a) || s.Remote.Holds(a) }) {
			continue
		}
		found[e.Key] = true
		for p := t.Entry(e.Parent); p != nil && !found[p.Key]; p = t.Entry(p.Parent) {
			found[p.Key] = true
		}
	}
	// A tunnel's SAs go with it; an IKE SA found because of one of its tunnels
	// does not bring the others.
	for i := range t.Entries {
		if e := &t.Entries[i]; e.Kind == SA && found[e.Parent] {
			found[e.Key] = true
		}
	}
	return found
}

// compareIDs orders indexes as the numbers they are made of.
func compareIDs(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(x), len(y)) {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return cmp.Compare(m, n)
		}
	}
	return cmp.Compare(len(x), len(y))
}
