package native

import (
	"context"
	"encoding/csv"
	"errors"
	"image"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/vpn"
)

func octetsCarried(n uint64) *uint64 { return &n }

func forNetworks(local, remote string) vpn.Selector {
	side := func(s string) vpn.Range {
		p := netip.MustParsePrefix(s)
		return vpn.Range{From: p.Addr(), To: netaddr.LastOf(p)}
	}
	return vpn.Selector{Local: side(local), Remote: side(remote)}
}

// ciscoVPN and fortiVPN are the two ends of one tunnel: 10.0.0.1, called core, on
// 203.0.113.2, and 10.0.0.5 on 198.51.100.34.
func ciscoVPN() *vpn.Table {
	word := func(n int64, name string) vpn.Word { return vpn.Word{N: n, Name: name, Given: true} }
	hq, dc := netip.MustParseAddr("203.0.113.2"), netip.MustParseAddr("198.51.100.34")
	return arranged(&vpn.Table{Family: "Cisco", From: []string{"cipSecTunnelTable"}, Addresses: []netip.Addr{netip.MustParseAddr("10.0.0.1"), hq},
		Entries: []vpn.Entry{
			{Kind: vpn.IKE, Key: "ike.7", ID: "7", Local: hq, Remote: dc, State: vpn.Up, Status: word(1, "active"), Active: 90000, In: octetsCarried(900), Out: octetsCarried(800),
				Facts: []vpn.Fact{{What: vpn.Encryption, Text: "6", N: 6, Given: true}, {What: vpn.RemoteIdentity, Text: "gate.example", Given: true}, {What: vpn.Lifetime, N: 86400, Given: true}, {What: vpn.InDrops}}},
			{Kind: vpn.Tunnel, Key: "tun.70", Parent: "ike.7", ParentID: "7", ID: "70", Local: hq, Remote: dc, State: vpn.Up, Status: word(1, "active"), Active: 3600, In: octetsCarried(0), Out: octetsCarried(5 << 20),
				Selectors: []vpn.Selector{forNetworks("10.20.0.0/24", "172.16.10.0/24"), forNetworks("10.21.0.0/24", "172.16.10.0/24")},
				Facts:     []vpn.Fact{{What: vpn.LifeSize, Given: true}, {What: vpn.InReplays, N: 1234, Given: true}}},
			{Kind: vpn.SA, Key: "sa.1", Parent: "tun.70", ParentID: "70", ID: "70.1", Way: vpn.Inbound, SPI: 0xABCDEF, Protocol: word(2, "esp"), State: vpn.Up, Status: word(1, "active"), Active: -1},
			{Kind: vpn.SA, Key: "sa.2", Parent: "tun.70", ParentID: "70", ID: "70.2", Way: vpn.Outbound, SPI: 0x1000, Protocol: word(2, "esp"), State: vpn.Expiring, Status: word(2, "expiring"), Active: -1},
			{Kind: vpn.Tunnel, Key: "tun.80", ParentID: "3", ID: "80", Local: hq, Remote: netip.MustParseAddr("192.0.2.9"), RemoteName: "=cmd", State: vpn.Up, Status: word(1, "active"), Active: 60},
		}})
}

func fortiVPN() *vpn.Table {
	word := func(n int64, name string) vpn.Word { return vpn.Word{N: n, Name: name, Given: true} }
	return arranged(&vpn.Table{Family: "Fortinet", From: []string{"fgVpnTunTable"}, Addresses: []netip.Addr{netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("198.51.100.34")},
		Entries: []vpn.Entry{
			{Kind: vpn.Tunnel, Key: "t.1", ID: "1.1", Name: "to-hq", Part: "to-hq-p2", Remote: netip.MustParseAddr("203.0.113.2"), State: vpn.Up, Status: word(2, "up"), Active: -1,
				In: octetsCarried(1 << 30), Out: octetsCarried(5), Selectors: []vpn.Selector{forNetworks("172.16.10.0/24", "10.20.0.0/24")}},
			{Kind: vpn.Tunnel, Key: "t.2", ID: "2.1", Name: "to-store", Remote: netip.MustParseAddr("192.0.2.144"), State: vpn.Down, Status: word(1, "down"), Active: -1,
				Selectors: []vpn.Selector{forNetworks("0.0.0.0/0", "0.0.0.0/0")}},
			{Kind: vpn.Tunnel, Key: "d.1", ID: "1", Dialup: true, Remote: netip.MustParseAddr("192.0.2.61"), Active: -1},
		}})
}

// arranged is a table as ReadVPN leaves it.
func arranged(t *vpn.Table) *vpn.Table {
	t.Arrange()
	return t
}

func readVPN(t *testing.T) (*shell, *vpnPage) {
	t.Helper()
	s := openNetwork(t, netVPN)
	p := &s.u.network.vpn
	s.app.tunnelled = func(_ context.Context, device string, said func(int)) (*vpn.Table, error) {
		said(3)
		if device == "10.0.0.1" {
			return ciscoVPN(), nil
		}
		return fortiVPN(), nil
	}
	s.wants("The IPsec tunnels of each device: between which ends, for which networks, since when, and what they carried.")
	s.push(&p.run)
	s.settle("the tunnels", func() bool { return p.left == 0 && p.found.counts[vpnAll] == 8 })
	s.frame()
	s.frame()
	return s, p
}

func vpnShown(p *vpnPage) []string {
	var out []string
	for _, i := range p.table.Rows() {
		r := p.found.rows[i]
		out = append(out, strings.Repeat(">", r.level)+r.ID)
	}
	return out
}

// Every row is under the one it belongs to, and each end names the other.
func TestTheVPNsOfTheDevicesChosen(t *testing.T) {
	s, p := readVPN(t)
	if got := s.app.netCalls(); len(got) != 2 || !slices.Contains(got, "vpn 10.0.0.1") || !slices.Contains(got, "vpn 10.0.0.5") {
		t.Errorf("asked %v", got)
	}
	if got := vpnShown(p); !slices.Equal(got, []string{"7", ">70", ">>70.1", ">>70.2", "80", "1.1", "2.1", "1"}) {
		t.Errorf("in the order %v", got)
	}
	s.wants("IKE SA", "IPsec tunnel", "Inbound SA", "Outbound SA", "Dial-up tunnel", "0x00abcdef", "to-hq / to-hq-p2", "10.20.0.0/24 ↔ 172.16.10.0/24", "+1",
		"Up", "Down", "Expiring", "Connected", "All (8)", "IKE SAs (1)", "Tunnels (5)", "IPsec SAs (2)", "Down (1)", "1d 1h 0m", "5.0 MiB",
		"A Cisco lists a tunnel only while it is up: one that is down is missing here, not shown as down.")
	if a, b := p.found.rows[1], p.found.rows[5]; !slices.Equal(a.peers, []string{"10.0.0.5"}) || !slices.Equal(b.peers, []string{"10.0.0.1"}) {
		t.Errorf("the ends are %v and %v", a.peers, b.peers)
	}

	for kind, want := range map[int][]string{vpnIKE: {"7"}, vpnTunnels: {"70", "80", "1.1", "2.1", "1"}, vpnSAs: {"70.1", "70.2"}, vpnDown: {"2.1"}} {
		p.kinds.Selected = kind
		s.frame()
		s.frame()
		if got := vpnShown(p); !slices.Equal(got, want) {
			t.Errorf("choice %d: %v", kind, got)
		}
	}
	p.kinds.Selected = vpnAll

	// The FortiGate alone: the word on Cisco's tables is not about it.
	s.push(clickOf(p.chips, "10.0.0.5"))
	s.frame()
	s.frame()
	if len(p.found.rows) != 3 || strings.Contains(s.drawn(), "A Cisco lists") {
		t.Errorf("%d rows; %s", len(p.found.rows), s.drawn())
	}
}

// An address gives the tunnels it goes through, with what is above and under
// them, on each device.
func TestTheTunnelOfAnAddress(t *testing.T) {
	s, p := readVPN(t)
	look := func(address string) []string {
		p.find.SetText(address)
		s.frame()
		s.frame()
		return vpnShown(p)
	}
	if got := look("172.16.10.9"); !slices.Equal(got, []string{"7", ">70", ">>70.1", ">>70.2", "1.1", "2.1"}) {
		t.Errorf("behind the other end: %v", got)
	}
	s.wants("A tunnel for 0.0.0.0/0 takes whatever is routed into it: the Routes view says whether this address is.")
	if got := look("192.0.2.9"); !slices.Equal(got, []string{"80", "2.1"}) {
		t.Errorf("an end: %v", got)
	}
	look("198.51.100.34")
	s.wants("198.51.100.34 is an address of 10.0.0.5.")
	if got := look("2001:db8::1"); got != nil {
		t.Errorf("nobody's: %v", got)
	}
	s.wants("No tunnel for 2001:db8::1 on core, 10.0.0.5.")
	s.tick(&p.onlyHits)
	s.frame()
	if got := look("172.16.10.9"); len(got) != 8 {
		t.Errorf("among the others: %v", got)
	}
	if got := look("172.16"); len(got) != 8 || p.found.address.IsValid() {
		t.Errorf("no address: %v", got)
	}
}

// What a device says of a row is under that row's name, and what it does not say
// is said to be missing: the tunnel's counters are never those of its SA.
func TestTheDetailsOfASecurityAssociation(t *testing.T) {
	s, p := readVPN(t)
	open := func(id string) string {
		t.Helper()
		i := slices.IndexFunc(p.found.rows, func(r vpnRow) bool { return r.ID == id })
		p.open = p.found.rows[i].key()
		s.frame()
		s.frame()
		return s.drawn()
	}
	s.size = image.Pt(1700, 1500)
	s.frame()
	s.frame()
	at := s.textAt("0x00abcdef")
	s.click(at.Min.X+10, at.Min.Y+8)
	s.frame()
	s.frame()
	if p.open != "10.0.0.1|sa.1" {
		t.Fatalf("%q is open", p.open)
	}
	// The arrows go to the next one.
	s.press(key.NameDownArrow, 0)
	s.frame()
	if p.open != "10.0.0.1|sa.2" {
		t.Errorf("%q is open after the arrow", p.open)
	}
	s.press(key.NameUpArrow, 0)
	s.frame()
	s.frame()
	s.wants("As core says it", "Inbound SA 0x00abcdef", "ESP", "active(1)",
		"Of one SA the device says no more. What follows is its tunnel's, both ways and all its SAs together.",
		"IPsec tunnel #70", "1,234", "Agreed lifetime in octets", "None", "IKE SA #7",
		"It is up and has sent, but received nothing: the other end, or what is between the two, may be losing it.")
	open("7")
	s.wants("gate.example", "1d 0h 0m", "Not given by the device: Dropped on arrival.",
		"A number alone is one the MIB has no name for: it is shown as the device sent it.")
	if drawn := open("80"); strings.Contains(drawn, "active(1)\nEncryption") {
		t.Errorf("the encryption of another: %s", drawn)
	}
	s.wants("Its IKE SA, 3, is not listed any more: the tunnel goes on until its own keys end.")
	open("1")
	s.wants("Dial-up tunnel #1", "Not given by the device: Status given, Networks, Up for, Received, Sent.")

	// Read again, the row is still the one open; gone, its details go.
	s.app.tunnelled = func(_ context.Context, device string, _ func(int)) (*vpn.Table, error) {
		if device == "10.0.0.5" {
			return fortiVPN(), nil
		}
		return arranged(&vpn.Table{Family: "Cisco"}), nil
	}
	s.push(&p.again)
	s.settle("read again", func() bool { return p.left == 0 })
	s.frame()
	if p.opened() == nil {
		t.Error("the row open is lost")
	}
	s.wants("Lists no tunnel: core. Their VPN tables are there, and empty.")
	p.open = "10.0.0.1|sa.1"
	s.frame()
	if p.opened() != nil {
		t.Error("the details of a row that is gone")
	}
	s.frame()
	p.open = "10.0.0.5|t.1"
	s.frame()
	s.push(&p.close)
	if p.open != "" {
		t.Error("the details are not closed")
	}
}

// A device that failed, one that has no table read here and one whose reading
// was stopped are three things to say.
func TestVPNsThatCouldNotBeRead(t *testing.T) {
	s, p := readVPN(t)
	s.app.tunnelled = func(_ context.Context, device string, _ func(int)) (*vpn.Table, error) {
		if device == "10.0.0.1" {
			return nil, errors.New("10.0.0.1: request timeout")
		}
		return arranged(&vpn.Table{}), nil
	}
	p.devices = nil
	s.frame()
	s.push(&p.run)
	s.settle("the second reading", func() bool { return p.left == 0 && len(p.devices) == 2 })
	s.frame()
	s.wants("core: 10.0.0.1: request timeout",
		"Gives none of the VPN tables read here: 10.0.0.5. Either it is neither a Cisco nor a FortiGate, or its SNMP view hides them.")

	// Both are waited for: one stopped before it began has nothing to say.
	var asked atomic.Int32
	s.app.tunnelled = func(ctx context.Context, _ string, _ func(int)) (*vpn.Table, error) {
		asked.Add(1)
		<-ctx.Done()
		half := ciscoVPN()
		half.More, half.Unread = true, 2
		return half, ctx.Err()
	}
	p.devices = nil
	s.frame()
	s.push(&p.run)
	s.settle("being read", func() bool { return p.left == 2 && asked.Load() == 2 })
	s.push(&p.run)
	s.settle("stopped", func() bool { return p.left == 0 })
	s.frame()
	s.frame()
	s.wants("core: stopped before the end, some rows are missing.", "core: one of its tables is longer than what is read of it, some rows are missing.",
		"core: 2 rows could not be read.")
}

// The file has a column for all there may be, and nothing where the device gave
// nothing.
func TestTheVPNsAreSaved(t *testing.T) {
	s, p := readVPN(t)
	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "vpn.csv")}
	s.u.files = fd
	p.table.Sort = kit.TableSort{On: true, Col: vpnName}
	s.frame()
	s.frame()
	s.push(&p.csv)
	s.settle("the CSV", func() bool { return slices.Contains(s.said, "Saved to "+fd.path) })
	written, _ := os.ReadFile(fd.path)
	lines, err := csv.NewReader(strings.NewReader(string(written))).ReadAll()
	if err != nil || len(lines) != 9 {
		t.Fatalf("%d lines, %v:\n%s", len(lines), err, written)
	}
	cell := func(id, column string) string {
		t.Helper()
		col, row := slices.Index(lines[0], column), slices.IndexFunc(lines, func(l []string) bool { return l[4] == id })
		if col < 0 || row < 0 {
			t.Fatalf("no %s of %s", column, id)
		}
		return lines[row][col]
	}
	for _, c := range []struct{ id, column, want string }{
		{"7", "kind", "ikeSA"}, {"7", "encryption", "6"}, {"7", "inDropped", ""}, {"7", "lifetime(s)", "86400"}, {"7", "active(s)", "90000"},
		{"70", "belongsTo", "7"}, {"70", "inReplays", "1234"}, {"70", "inOctets", "0"}, {"70", "networks", "10.20.0.0/24 ↔ 172.16.10.0/24 10.21.0.0/24 ↔ 172.16.10.0/24"}, {"70", "peerDevice", "10.0.0.5"},
		{"70.1", "spi", "0x00abcdef"}, {"70.1", "direction", "in"}, {"70.1", "protocol", "esp(2)"}, {"70.1", "inOctets", ""}, {"70.2", "state", "expiring"},
		{"80", "peerIdentity", "'=cmd"}, {"80", "inOctets", ""}, {"1.1", "name", "to-hq"}, {"1.1", "peerDevice", "core"}, {"1.1", "active(s)", ""}, {"2.1", "status", "down(1)"}, {"1", "dialup", "true"}, {"1", "status", ""},
	} {
		if got := cell(c.id, c.column); got != c.want {
			t.Errorf("%s of %s is %q", c.column, c.id, got)
		}
	}
}

func TestVPNsAreMasked(t *testing.T) {
	s, p := readVPN(t)
	s.u.anon.on = true
	p.open = "10.0.0.1|ike.7"
	s.frame()
	s.frame()
	drawn := s.drawn()
	p.open = "10.0.0.5|t.1"
	s.frame()
	s.frame()
	drawn += s.drawn()
	for _, secret := range []string{"203.0.113", "198.51.100", "10.20.", "172.16", "192.0.2", "to-hq", "to-store", "core", "gate.example", "=cmd"} {
		if strings.Contains(drawn, secret) {
			t.Errorf("%q is drawn", secret)
		}
	}
	s.wants("0.0.0.0/0 ↔ 0.0.0.0/0")
}

// Every fact has a name, in every language.
func TestEveryVPNFactIsNamed(t *testing.T) {
	for _, lang := range []string{"en", "fr", "de", "es", "zh"} {
		tr := inWords(t, lang)
		seen := map[string]bool{}
		for _, w := range vpn.Whats() {
			key := vpnFacts[w].key
			name := tr.T(key)
			if key == "" || name == key || seen[name] {
				t.Errorf("%s in %s is %q", w, lang, name)
			}
			seen[name] = true
		}
	}
}
