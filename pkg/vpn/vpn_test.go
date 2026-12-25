package vpn

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/gosnmp/gosnmp"
)

// answers are what a device says, by OID.
type answers map[string]any

// read reads a device's answers as internal/app does, a table after the other.
func read(t *testing.T, family string, says answers) *Table {
	t.Helper()
	tab := &Table{Family: family}
	i := slices.IndexFunc(Families, func(f Family) bool { return f.Name == family })
	for _, s := range Families[i].Sources {
		if !tab.Wants(s) {
			continue
		}
		rows := map[string]Row{}
		for oid, v := range says {
			for _, col := range s.Columns {
				if at, ok := strings.CutPrefix(oid, col+"."); ok {
					if rows[at].Cells == nil {
						rows[at] = Row{at, map[string]gosnmp.SnmpPDU{}}
					}
					rows[at].Cells[col] = gosnmp.SnmpPDU{Name: oid, Value: v}
				}
			}
		}
		var list []Row
		for _, r := range rows {
			list = append(list, r)
		}
		slices.SortFunc(list, func(a, b Row) int { return compareIDs(a.Instance, b.Instance) })
		tab.Add(s, list)
	}
	tab.Arrange()
	return tab
}

// row adds the cells of a row, by column number.
func (a answers) row(entry, instance string, cells map[int]any) {
	for c, v := range cells {
		a[source("", entry, nil, c).Columns[0]+"."+instance] = v
	}
}

func fact(e *Entry, w What) Fact {
	for _, f := range e.Facts {
		if f.What == w {
			return f
		}
	}
	return Fact{What: w, Text: "?"}
}

func ip(s string) netip.Addr { return netip.MustParseAddr(s) }

// octetsOf is an address as Cisco sends it.
func octetsOf(s string) []byte { return ip(s).AsSlice() }

// What an ASA on 9.12 sends: algorithms past the last its MIB names, no table of
// networks nor of SPIs, and tunnels under two IKE SAs.
func asa() answers {
	a := answers{}
	a.row(cikeTunnel, "13876", map[int]any{4: octetsOf("203.0.113.5"), 6: 1, 7: []byte("198.51.100.7"), 8: octetsOf("198.51.100.7"), 10: 2, 11: 3,
		12: 6, 13: 3, 14: 2, 15: 86400, 16: 19152400, 19: uint32(50118), 27: uint32(7356), 35: 1})
	a.row(cikeTunnel, "14310", map[int]any{4: octetsOf("203.0.113.5"), 6: 2, 7: []byte("store.example"), 8: octetsOf("198.51.100.9"), 10: 3, 13: 1, 16: 1424200, 35: 1})
	for _, id := range []string{"3459", "3395"} {
		a.row(cipSecTunnel, id, map[int]any{2: 13876, 4: octetsOf("203.0.113.5"), 5: octetsOf("198.51.100.7"), 6: 1, 7: 1, 8: 4608000, 9: 28800, 10: 19152100,
			16: 1, 17: 4, 19: 3, 26: uint32(2243185), 27: uint64(2243185), 34: uint32(0), 39: uint32(5), 41: uint32(2), 51: 1})
	}
	a.row(cipSecTunnel, "3455", map[int]any{2: 14310, 4: octetsOf("203.0.113.5"), 5: octetsOf("198.51.100.9"), 51: 1})
	return a
}

func TestAnASA(t *testing.T) {
	tab := read(t, "Cisco", asa())
	var ids []string
	for _, e := range tab.Entries {
		ids = append(ids, strings.Repeat(" ", tab.Level(&e))+e.ID)
	}
	if want := []string{"13876", " 3395", " 3459", "14310", " 3455"}; !slices.Equal(ids, want) || tab.Unread != 0 {
		t.Fatalf("%v, %d unread", ids, tab.Unread)
	}
	if !slices.Equal(tab.From, []string{"cikeTunnelTable", "cipSecTunnelTable"}) {
		t.Errorf("from %v", tab.From)
	}
	ike, tunnel := &tab.Entries[0], &tab.Entries[1]
	if ike.State != Up || ike.Status.String() != "active(1)" || ike.Active != 191524 || ike.Remote != ip("198.51.100.7") || ike.RemoteName != "" || *ike.In != 50118 {
		t.Errorf("%+v", ike)
	}
	if other := &tab.Entries[3]; other.RemoteName != "store.example" || other.In != nil {
		t.Errorf("%+v", other)
	}
	// A number the MIB has no name for is given as the number, never as a guess.
	for w, want := range map[What]string{Mode: "aggressive(2)", Encryption: "6", Hash: "sha(3)", DHGroup: "dhGroup2(3)", Authentication: "preSharedKey(2)"} {
		if f := fact(ike, w); !f.Given || f.Text != want {
			t.Errorf("%s: %+v", w, f)
		}
	}
	// What was not sent is not given, and is no zero.
	if f := fact(ike, InDrops); f.Given || f.N != 0 {
		t.Errorf("dropped: %+v", f)
	}
	if f := fact(tunnel, InReplays); !f.Given || f.N != 0 {
		t.Errorf("replays: %+v", f)
	}
	if f := fact(tunnel, LifeSize); f.N != 4608000*1024 {
		t.Errorf("its life in octets: %+v", f)
	}
	// Out of the 32-bit counter and its wraps, where the 64-bit one is missing.
	if *tunnel.In != 2243185 || *tunnel.Out != 2<<32+5 {
		t.Errorf("carried %d and %d", *tunnel.In, *tunnel.Out)
	}
	if n, down := tab.Count(Tunnel); n != 3 || down != 0 {
		t.Errorf("%d tunnels, %d down", n, down)
	}
}

// A router gives a tunnel's networks and its SAs too.
func TestACiscoRouter(t *testing.T) {
	a := asa()
	mask := []byte{255, 255, 0, 0}
	a.row(cipSecEndPt, "3395.1", map[int]any{3: 3, 4: octetsOf("10.0.0.0"), 5: mask, 6: 0, 7: 0, 9: 3, 10: octetsOf("172.16.10.0"), 11: []byte{255, 255, 255, 0}, 13: 0})
	a.row(cipSecEndPt, "3395.2", map[int]any{3: 1, 4: octetsOf("10.1.1.1"), 5: octetsOf("10.1.1.1"), 6: 6, 7: 0, 9: 2, 10: octetsOf("172.16.20.5"), 11: octetsOf("172.16.20.9"), 13: 443})
	a.row(cipSecEndPt, "77.1", map[int]any{3: 3, 4: octetsOf("10.0.0.0"), 5: mask, 9: 3, 10: octetsOf("10.9.0.0"), 11: mask}) // its tunnel has just ended
	a.row(cipSecSpi, "3395.1", map[int]any{2: 1, 3: uint32(0xFEDCBA98), 4: 2, 5: 1})
	a.row(cipSecSpi, "3395.2", map[int]any{2: 2, 3: uint32(0x1000), 4: 2, 5: 2})
	a.row(cipSecSpi, "3395.3", map[int]any{2: 3, 3: uint32(9), 4: 2, 5: 1}) // no such way
	a.row(cipSecSpi, "77.1", map[int]any{2: 1, 3: uint32(8), 4: 1, 5: 9})
	a.row(cipSecTunnel, "3500", map[int]any{2: 990, 5: octetsOf("192.0.2.9"), 51: 1})
	tab := read(t, "Cisco", a)
	if tab.Unread != 1 {
		t.Errorf("%d unread", tab.Unread)
	}
	tunnel := tab.Entry(ciscoTunnelKey + "3395")
	if len(tunnel.Selectors) != 2 {
		t.Fatalf("%+v", tunnel.Selectors)
	}
	if s := tunnel.Selectors[0]; s.Local.String() != "10.0.0.0/16" || s.Remote.String() != "172.16.10.0/24" {
		t.Errorf("%v to %v", s.Local, s.Remote)
	}
	if s := tunnel.Selectors[1]; s.Local.String() != "10.1.1.1" || s.Remote.String() != "172.16.20.5-172.16.20.9" || s.Protocol != 6 || s.RemotePort != 443 {
		t.Errorf("%v to %v: %+v", s.Local, s.Remote, s)
	}
	sas := tab.Children(tunnel.Key)
	if len(sas) != 2 || sas[0].Way != Inbound || sas[0].SPI != 0xFEDCBA98 || sas[0].State != Up || sas[1].Way != Outbound || sas[1].State != Expiring || sas[1].Protocol.Name != "esp" {
		t.Fatalf("%+v", sas)
	}
	// An SA has no counters of its own, and its tunnel's are not passed off as its.
	if sas[0].In != nil || sas[0].Out != nil || sas[0].Active != -1 || len(sas[0].Facts) != 0 {
		t.Errorf("%+v", sas[0])
	}
	// What it belongs to is gone: the number stays, and it stands alone.
	if e := tab.Entry(ciscoTunnelKey + "3500"); e.Parent != "" || e.ParentID != "990" || tab.Level(e) != 0 {
		t.Errorf("%+v", e)
	}
	if e := tab.Entry(ciscoSPIKey + "77.1"); e == nil || e.Parent != "" || e.State != NotSaid || e.Status.String() != "9" {
		t.Errorf("%+v", e)
	}
	if n, _ := tab.Count(SA); n != 3 {
		t.Errorf("%d SAs", n)
	}

	// An address is looked for in the networks and at the ends, with what is above
	// and the SAs below, and not the other tunnels of the same IKE SA.
	keys := func(address string) []string {
		var out []string
		found := tab.Find(ip(address))
		for _, e := range tab.Entries {
			if found[e.Key] {
				out = append(out, e.ID)
			}
		}
		return out
	}
	if got := keys("172.16.10.8"); !slices.Equal(got, []string{"13876", "3395", "3395.1", "3395.2"}) {
		t.Errorf("a network: %v", got)
	}
	if got := keys("198.51.100.9"); !slices.Equal(got, []string{"14310", "3455"}) {
		t.Errorf("an end: %v", got)
	}
	if got := keys("192.168.77.1"); got != nil {
		t.Errorf("nobody's: %v", got)
	}
}

// fortinet60F is what a FortiGate 60F on 7.4 sends of a tunnel, in the table of
// 2020.
func fortinet60F() answers {
	a := answers{}
	a.row(fgVpn2Tun, "1.1", map[int]any{2: []byte("to-hq"), 3: []byte("to-hq-p2"), 4: 1, 5: octetsOf("198.51.100.7"), 6: uint32(0), 8: octetsOf("203.0.113.9"), 9: uint32(0),
		11: octetsOf("172.18.255.0"), 13: octetsOf("172.18.255.255"), 14: uint32(0), 16: octetsOf("10.250.0.0"), 18: octetsOf("10.251.255.255"), 19: uint32(0), 20: 0,
		21: uint32(28533), 22: uint32(0), 23: uint32(20532), 24: uint64(48612092), 25: uint64(70726487), 26: 2, 27: 1})
	a.row(fgVpn2Tun, "2.3", map[int]any{2: []byte("six"), 3: []byte("extra"), 5: octetsOf("2001:db8::2"), 8: octetsOf("2001:db8::1"),
		11: octetsOf("0.0.0.0"), 13: octetsOf("255.255.255.255"), 16: octetsOf("0.0.0.0"), 18: octetsOf("255.255.255.255"), 26: 1, 27: 3})
	// The older table has the IPv4 ones again.
	a.row(fgVpnTun, "1.1", map[int]any{2: []byte("to-hq"), 3: []byte("to-hq-p2"), 4: "198.51.100.7", 20: 2})
	a.row(fgVirtualEntry, "1", map[int]any{2: []byte("root")})
	return a
}

func TestAFortiGate(t *testing.T) {
	tab := read(t, "Fortinet", fortinet60F())
	if len(tab.Entries) != 2 || !slices.Equal(tab.From, []string{"fgVpn2TunTable"}) || tab.Unread != 0 {
		t.Fatalf("%d from %v, %d unread", len(tab.Entries), tab.From, tab.Unread)
	}
	hq, six := &tab.Entries[0], &tab.Entries[1]
	if hq.Kind != Tunnel || hq.Name != "to-hq" || hq.Part != "to-hq-p2" || hq.State != Up || hq.Status.String() != "up(2)" || hq.Remote != ip("198.51.100.7") || *hq.Out != 70726487 || hq.Active != -1 {
		t.Errorf("%+v", hq)
	}
	if s := hq.Selectors[0]; s.Local.String() != "172.18.255.0/24" || s.Remote.String() != "10.250.0.0/15" {
		t.Errorf("%v to %v", s.Local, s.Remote)
	}
	if f := fact(hq, Domain); f.Text != "root" {
		t.Errorf("its domain: %+v", f)
	}
	if six.State != Down || six.Remote != ip("2001:db8::2") || six.Selectors[0].Remote.String() != "0.0.0.0/0" || fact(six, Domain).Text != "3" || six.In != nil {
		t.Errorf("%+v", six)
	}
	if n, down := tab.Count(Tunnel); n != 2 || down != 1 {
		t.Errorf("%d tunnels, %d down", n, down)
	}
}

// Before 2021 the tunnels had one number, and a device gives only some of the
// columns: what is missing is said to be, and nothing is made of it.
func TestAnOlderFortiGate(t *testing.T) {
	a := answers{}
	a.row(fgVpnTun, "1", map[int]any{2: []byte("datacenter\x00"), 3: []byte("net\nwork"), 4: "192.168.1.1", 20: 1})
	a.row(fgVpnTun, "2.1", map[int]any{2: []byte("b\xe9ta"), 4: "0.0.0.0", 20: 7})
	a.row(fgVpnDialup, "9", map[int]any{2: "192.0.2.61", 3: 43200, 4: 1200, 5: "10.61.0.0", 6: "255.255.255.0", 7: "10.1.0.0", 8: 1, 9: uint64(5), 10: uint64(6)})
	tab := read(t, "Fortinet", a)
	if len(tab.Entries) != 3 || !slices.Equal(tab.From, []string{"fgVpnTunTable", "fgVpnDialupTable"}) {
		t.Fatalf("%+v from %v", tab.Entries, tab.From)
	}
	old := tab.Entry("fgVpnTunTable.1")
	if old.Name != "datacenter" || old.Part != "net work" || old.State != Down || old.Selectors != nil || old.In != nil || old.Local.IsValid() || fact(old, Timeout).Given {
		t.Errorf("%+v", old)
	}
	if e := tab.Entry("fgVpnTunTable.2.1"); e.Name != "béta" || e.Remote.IsValid() || e.State != NotSaid || e.Status.String() != "7" {
		t.Errorf("%+v", e)
	}
	in := tab.Entry("fgVpnDialupTable.9")
	if !in.Dialup || in.State != NotSaid || in.Status.String() != "" || in.Selectors[0].Remote.String() != "10.61.0.0/24" || in.Selectors[0].Local.String() != "10.1.0.0" || fact(in, NextKeys).N != 1200 {
		t.Errorf("%+v", in)
	}
}

func TestARange(t *testing.T) {
	for _, c := range []struct{ from, to, want string }{
		{"10.0.0.0", "10.0.0.255", "10.0.0.0/24"},
		{"0.0.0.0", "255.255.255.255", "0.0.0.0/0"},
		{"0.0.0.0", "0.0.0.0", "0.0.0.0"},
		{"10.0.0.1", "10.0.0.1", "10.0.0.1"},
		{"10.0.0.1", "10.0.0.2", "10.0.0.1-10.0.0.2"},
		{"10.0.0.2", "10.0.0.3", "10.0.0.2/31"},
		{"2001:db8::", "2001:db8::ffff:ffff:ffff:ffff", "2001:db8::/64"},
		{"10.0.0.9", "10.0.0.1", "10.0.0.9-10.0.0.1"},
	} {
		if got := (Range{ip(c.from), ip(c.to)}).String(); got != c.want {
			t.Errorf("%s to %s: %s", c.from, c.to, got)
		}
	}
	for _, c := range []struct{ address, mask, want string }{
		{"10.0.0.0", "255.0.0.0", "10.0.0.0/8"},
		{"10.0.0.7", "255.255.255.255", "10.0.0.7"},
		{"0.0.0.0", "0.0.0.0", "0.0.0.0/0"},
		{"10.0.0.0", "0.0.0.0", "10.0.0.0"},                 // no mask was given
		{"10.0.0.0", "10.0.0.255", "10.0.0.0/24"},           // the end of a range
		{"10.0.0.0", "255.0.255.0", "10.0.0.0-255.0.255.0"}, // no mask at all
	} {
		if got := masked(ip(c.address), ip(c.mask)).String(); got != c.want {
			t.Errorf("%s by %s: %s", c.address, c.mask, got)
		}
	}
	if (Range{}).Holds(ip("10.0.0.1")) || (Range{ip("10.0.0.0"), ip("10.0.0.9")}).Holds(ip("::1")) {
		t.Error("holds what it does not")
	}
}

// Every column read is asked for: one that is not would read as something the
// device keeps to itself.
func TestEveryColumnReadIsAskedFor(t *testing.T) {
	for _, f := range Families {
		for _, s := range f.Sources {
			asked := map[string]bool{}
			for _, c := range s.Columns {
				if asked[c] {
					t.Errorf("%s asks for %s twice", s.Name, c)
				}
				asked[c] = true
			}
			missed := map[string]bool{}
			cells := watched{s, asked, missed}
			cells.read(t)
			for c := range missed {
				t.Errorf("%s reads %s and does not ask for it", s.Name, c)
			}
		}
	}
}

// watched reads a row in which each column in turn is the only one: a source
// whose answer changes with a column it does not ask for has forgotten it.
type watched struct {
	Source
	asked, missed map[string]bool
}

func (w watched) read(t *testing.T) {
	t.Helper()
	instance := "1"
	if w.Name == "cipSecEndPtTable" || w.Name == "cipSecSpiTable" {
		instance = "1.1"
	}
	says := func(cells map[string]gosnmp.SnmpPDU) string {
		tab := &Table{}
		tab.add(Entry{Key: ciscoTunnelKey + "1"})
		w.Source.read(tab, row{Row{instance, cells}, w.entry})
		var out strings.Builder
		for _, e := range tab.Entries {
			out.WriteString(e.Name + e.Part + e.RemoteName + e.ParentID + e.Local.String() + e.Remote.String() + e.Status.String())
			for _, f := range e.Facts {
				out.WriteString(f.Text)
				if f.Given {
					out.WriteString("+")
				}
			}
			for _, n := range []*uint64{e.In, e.Out} {
				if n != nil {
					out.WriteString("#")
				}
			}
		}
		return out.String()
	}
	none := says(nil)
	for c := 1; c < 60; c++ {
		col := source("", w.entry, nil, c).Columns[0]
		if w.asked[col] {
			continue
		}
		for _, v := range []any{1, uint64(1), "10.0.0.1", []byte{10, 0, 0, 1}} {
			if says(map[string]gosnmp.SnmpPDU{col: {Value: v}}) != none {
				w.missed[col] = true
			}
		}
	}
}

func TestEveryFactHasAName(t *testing.T) {
	seen := map[string]bool{}
	for _, w := range Whats() {
		if w.String() == "" || seen[w.String()] {
			t.Errorf("fact %d is called %q", w, w)
		}
		seen[w.String()] = true
	}
}
