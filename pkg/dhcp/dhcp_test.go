package dhcp

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"SnmpLens/pkg/finding"
)

// said is a server's answer to a question.
type said struct {
	kind                      byte
	address, relay, next      string
	sname, file               string
	options                   map[byte][]byte
	overload                  byte
	inFile, inName            []byte
	otherQuestion, notAnAnser bool
}

func ip4(list ...string) []byte {
	var b []byte
	for _, s := range list {
		a := netip.MustParseAddr(s).As4()
		b = append(b, a[:]...)
	}
	return b
}

func secs(n uint32) []byte { return binary.BigEndian.AppendUint32(nil, n) }

func (s said) packet(question []byte) []byte {
	b := make([]byte, headLength)
	copy(b, question[:headLength])
	b[0] = 2
	if s.notAnAnser {
		b[0] = 1
	}
	if s.otherQuestion {
		b[4]++
	}
	for at, a := range map[int]string{16: s.address, 20: s.next, 24: s.relay} {
		if a != "" {
			copy(b[at:], ip4(a))
		}
	}
	copy(b[44:108], s.sname)
	copy(b[108:236], s.file)
	if s.inName != nil {
		copy(b[44:108], append(slices.Clone(s.inName), 255))
	}
	if s.inFile != nil {
		copy(b[108:236], append(slices.Clone(s.inFile), 255))
	}
	b = binary.BigEndian.AppendUint32(b, magic)
	b = append(b, optKind, 1, s.kind)
	if s.overload != 0 {
		b = append(b, optOverload, 1, s.overload)
	}
	for _, c := range slices.Sorted(func(yield func(byte) bool) {
		for c := range s.options {
			if !yield(c) {
				return
			}
		}
	}) {
		for v := s.options[c]; ; v = v[255:] { // cut in two when it is long
			n := min(len(v), 255)
			b = append(append(b, c, byte(n)), v[:n]...)
			if n < 255 {
				break
			}
		}
	}
	return append(b, 255)
}

func home() said {
	return said{kind: offer, address: "10.0.0.50", options: map[byte][]byte{
		optServer: ip4("10.0.0.1"), optMask: ip4("255.255.255.0"), optRouter: ip4("10.0.0.1"), optDNS: ip4("10.0.0.2", "10.0.0.3"),
		optDomain: []byte("corp.example\x00"), optLease: secs(86400), optRenew: secs(43200), optRebind: secs(75600),
	}}
}

func with(s said, code byte, value []byte) said {
	s.options = cloned(s.options)
	if value == nil {
		delete(s.options, code)
	} else {
		s.options[code] = value
	}
	return s
}

func cloned(m map[byte][]byte) map[byte][]byte {
	out := map[byte][]byte{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

var testMAC = net.HardwareAddr{0, 1, 2, 3, 4, 5}

func TestTheQuestionIsOneAServerAnswers(t *testing.T) {
	b := ask(0x01020304, testMAC, 7, false)
	if len(b) < 300 || b[0] != 1 || b[1] != 1 || b[2] != 6 || !bytes.Equal(b[4:8], []byte{1, 2, 3, 4}) || b[9] != 7 || b[10] != 0x80 || !bytes.Equal(b[28:34], testMAC) {
		t.Fatalf("% x", b)
	}
	if !bytes.Equal(b[236:240], []byte{99, 130, 83, 99}) {
		t.Error("no cookie")
	}
	options := map[byte][]byte{}
	gather(options, b[240:])
	if !bytes.Equal(options[optKind], []byte{discover}) || !bytes.Equal(options[optAsked], asked) || options[optClass] != nil {
		t.Error(options)
	}
	options = map[byte][]byte{}
	gather(options, ask(1, testMAC, 0, true)[240:])
	if !strings.HasPrefix(string(options[optClass]), "PXEClient:Arch:00007") || !bytes.Equal(options[optArch], []byte{0, 7}) {
		t.Error("a machine that starts by the network does not say so", options)
	}
}

func TestAnOfferIsRead(t *testing.T) {
	q := ask(9, testMAC, 0, false)
	s := home()
	s.relay, s.next, s.file = "10.0.0.254", "10.0.0.9", "pxe/boot.efi"
	s.options[optSearch] = []byte("\x04corp\x07example\x00\x03lab\xc0\x05")
	s.options[optRoutes] = []byte{24, 10, 1, 2, 10, 0, 0, 7, 0, 10, 0, 0, 1}
	s.options[optMTU] = []byte{0x23, 0x28}
	s.options[optNTP] = ip4("10.0.0.4")
	s.options[optWPAD] = []byte("http://wpad.corp.example/wpad.dat\n")
	xid, o, err := read(s.packet(q))
	if err != nil || xid != 9 {
		t.Fatal(xid, err)
	}
	a := netip.MustParseAddr
	want := Offer{Server: a("10.0.0.1"), Relay: a("10.0.0.254"), Address: a("10.0.0.50"), Bits: 24, Routers: []netip.Addr{a("10.0.0.1")},
		DNS: []netip.Addr{a("10.0.0.2"), a("10.0.0.3")}, Domain: "corp.example", Search: []string{"corp.example", "lab.example"}, NTP: []netip.Addr{a("10.0.0.4")},
		Lease: 24 * time.Hour, Renew: 12 * time.Hour, Rebind: 21 * time.Hour, MTU: 9000,
		Routes: []Route{{netip.MustParsePrefix("10.1.2.0/24"), a("10.0.0.7")}, {netip.MustParsePrefix("0.0.0.0/0"), a("10.0.0.1")}},
		Proxy:  "http://wpad.corp.example/wpad.dat", BootServer: "10.0.0.9", BootFile: "pxe/boot.efi"}
	if !reflect.DeepEqual(o, want) {
		t.Errorf("%+v\nwanted\n%+v", o, want)
	}
	if o.Network() != netip.MustParsePrefix("10.0.0.0/24") {
		t.Error(o.Network())
	}
}

// Options go on in the fields of the boot file and of the server's name when there is no more
// room for them (RFC 2131 4.1), and one that is long is cut in two.
func TestOptionsAreReadWhereverTheyAre(t *testing.T) {
	s := home()
	delete(s.options, optDNS)
	delete(s.options, optDomain)
	s.overload = 3
	s.inFile = append([]byte{optDNS, 4}, ip4("9.9.9.9")...)
	s.inName = append([]byte{optDomain, 3}, "lan"...)
	s.options[optWPAD] = bytes.Repeat([]byte("p"), 300)
	_, o, err := read(s.packet(ask(1, testMAC, 0, false)))
	if err != nil || len(o.DNS) != 1 || o.DNS[0].String() != "9.9.9.9" || o.Domain != "lan" || len(o.Proxy) != 300 || o.BootFile != "" || o.BootServer != "" {
		t.Errorf("%v %+v", err, o)
	}
}

func TestALeaseThatNeverEnds(t *testing.T) {
	_, o, err := read(with(home(), optLease, secs(forever)).packet(ask(1, testMAC, 0, false)))
	if err != nil || o.Lease != Forever {
		t.Error(err, o.Lease)
	}
}

func TestWhatIsNoOfferIsLeft(t *testing.T) {
	q := ask(1, testMAC, 0, false)
	for name, b := range map[string][]byte{"nothing": nil, "short": make([]byte, 239), "a question": q, "another kind": said{kind: 5}.packet(q), "no kind": append(append([]byte{2, 1, 6, 0}, make([]byte, 232)...), 99, 130, 83, 99, 255)} {
		if _, _, err := read(b); err == nil {
			t.Error(name, "was read")
		}
	}
}

func FuzzRead(f *testing.F) {
	q := ask(1, testMAC, 0, false)
	s := home()
	s.options[optSearch] = []byte("\x04corp\xc0\x00")
	s.options[optRoutes] = []byte{33, 1}
	f.Add(s.packet(q))
	f.Add(q)
	f.Fuzz(func(t *testing.T, b []byte) {
		_, o, err := read(b)
		if err != nil {
			return
		}
		r := Report{Offers: []Offer{o, o}, Cards: []Card{{Asked: 1}}}
		r.judge(nil, true)
		if _, err := json.Marshal(r); err != nil {
			t.Error(err)
		}
	})
}

// network is a card on which servers answer.
type network struct {
	mu     sync.Mutex
	asked  [][]byte
	in     chan []byte
	from   chan string
	closed chan struct{}
	once   sync.Once
	answer func(question []byte, boot bool) []answer
}

type answer struct {
	from string
	said said
}

func (n *network) WriteTo(b []byte, to net.Addr) (int, error) {
	if to.String() != "255.255.255.255:67" {
		return 0, errors.New("asked " + to.String())
	}
	q := slices.Clone(b)
	n.mu.Lock()
	n.asked = append(n.asked, q)
	n.mu.Unlock()
	options := map[byte][]byte{}
	gather(options, q[240:])
	for _, a := range n.answer(q, options[optClass] != nil) {
		n.in <- a.said.packet(q)
		n.from <- a.from
	}
	return len(b), nil
}

func (n *network) ReadFrom(b []byte) (int, net.Addr, error) {
	select {
	case <-n.closed:
		return 0, nil, net.ErrClosed
	case p := <-n.in:
		return copy(b, p), net.UDPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(<-n.from), 67)), nil
	}
}

func (n *network) Close() error                     { n.once.Do(func() { close(n.closed) }); return nil }
func (n *network) LocalAddr() net.Addr              { return nil }
func (n *network) SetDeadline(time.Time) error      { return nil }
func (n *network) SetReadDeadline(time.Time) error  { return nil }
func (n *network) SetWriteDeadline(time.Time) error { return nil }

var eth = Card{Name: "eth0", MAC: testMAC.String(), mac: testMAC, Address: netip.MustParsePrefix("10.0.0.7/24"), Networks: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")}}

func find(t *testing.T, f Find, has []Given, answers ...func(question []byte, boot bool) []answer) (Report, []*network) {
	t.Helper()
	if f.For == 0 {
		f.For = 150 * time.Millisecond
	}
	var nets []*network
	var on []Card
	for i, a := range answers {
		c := eth
		if i > 0 {
			c.Name = "eth1"
		}
		on = append(on, c)
		nets = append(nets, &network{in: make(chan []byte, 200), from: make(chan string, 200), closed: make(chan struct{}), answer: a})
	}
	at := 0
	r, err := f.run(context.Background(), on, has, func(Card) (net.PacketConn, error) { at++; return nets[at-1], nil },
		func(_ context.Context, list []netip.Addr) map[netip.Addr]string {
			return map[netip.Addr]string{netip.MustParseAddr("10.0.0.1"): "00:11:22:33:44:55"}
		}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r, nets
}

func codes(list []finding.Finding) string {
	var out []string
	for _, f := range list {
		out = append(out, f.Code)
	}
	return strings.Join(out, " ")
}

func always(list ...answer) func([]byte, bool) []answer {
	return func(_ []byte, boot bool) []answer {
		if boot {
			return nil
		}
		return list
	}
}

func TestEachServerIsFoundOnce(t *testing.T) {
	other := with(home(), optServer, ip4("10.0.0.66"))
	other = with(other, optRouter, ip4("10.0.0.66"))
	other = with(other, optDNS, ip4("10.0.0.66"))
	other.address = "10.0.0.200"
	boot := said{kind: offer, next: "10.0.0.9", file: "boot.efi", options: map[byte][]byte{optServer: ip4("10.0.0.9"), optClass: []byte("PXEClient")}}
	elsewhere := home()
	elsewhere.otherQuestion = true
	elsewhere = with(elsewhere, optServer, ip4("1.1.1.1"))
	r, nets := find(t, Find{Known: []netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("10.0.0.3")}}, nil, func(_ []byte, b bool) []answer {
		if b {
			return []answer{{"10.0.0.9", boot}}
		}
		return []answer{{"10.0.0.1", home()}, {"10.0.0.1", home()}, {"10.0.0.66", other}, {"1.1.1.1", elsewhere}}
	})
	var servers []string
	for _, o := range r.Offers {
		servers = append(servers, o.Server.String())
	}
	slices.Sort(servers)
	if got := strings.Join(servers, " "); got != "10.0.0.1 10.0.0.66 10.0.0.9" {
		t.Error(got)
	}
	if len(nets[0].asked) != 2 || r.Cards[0].Asked != 2 {
		t.Error("asked", len(nets[0].asked), r.Cards[0].Asked)
	}
	for _, o := range r.Offers {
		if o.Server.String() == "10.0.0.1" && (o.MAC != "00:11:22:33:44:55" || o.Card != "eth0" || o.BootOnly) || o.Server.String() == "10.0.0.9" && !o.BootOnly {
			t.Errorf("%+v", o)
		}
	}
	if got := codes(r.Findings); got != "stranger stranger gatewaysDiffer dnsDiffer silent boot" {
		t.Error(got)
	}
}

// A server that answers a computer and a machine that starts by the network is one server.
func TestWhatAMachineThatStartsIsToldIsPutWithTheRest(t *testing.T) {
	r, _ := find(t, Find{}, nil, func(_ []byte, boot bool) []answer {
		s := home()
		if boot {
			s.next, s.file = "10.0.0.9", "boot.efi"
		}
		return []answer{{"10.0.0.1", s}}
	})
	if len(r.Offers) != 1 || r.Offers[0].BootFile != "boot.efi" || r.Offers[0].BootServer != "10.0.0.9" || r.Offers[0].BootOnly {
		t.Errorf("%+v", r.Offers)
	}
	if got := codes(r.Findings); got != "whose boot" {
		t.Error(got)
	}
}

func TestWhatIsWrongIsSaid(t *testing.T) {
	mine := []netip.Addr{netip.MustParseAddr("10.0.0.1")}
	for want, s := range map[string]said{
		"yours":                        home(),
		"gatewayOut yours":             with(home(), optRouter, ip4("10.0.1.1")),
		"noDNS yours":                  with(home(), optDNS, nil),
		"noMask yours":                 with(home(), optMask, nil),
		"yours noGateway":              with(home(), optRouter, nil),
		"yours brief":                  with(with(with(home(), optLease, secs(120)), optRenew, nil), optRebind, nil),
		"noLease yours":                with(home(), optLease, nil),
		"renewLate yours":              with(home(), optRenew, secs(80000)),
		"diverts yours":                with(home(), optRoutes, []byte{1, 128, 10, 0, 0, 1}),
		"yours proxy":                  with(home(), optWPAD, []byte("http://x/")),
		"noAddress yours":              {kind: offer, options: home().options},
		"gatewayOut noDNS yours":       with(with(home(), optRouter, ip4("10.0.1.1")), optDNS, nil),
		"otherNetwork yours noGateway": with(func() said { s := home(); s.address = "192.168.0.10"; return s }(), optRouter, nil),
	} {
		r, _ := find(t, Find{Known: mine}, nil, always(answer{"10.0.0.1", s}))
		if got := codes(r.Findings); got != want {
			t.Errorf("%q, wanted %q", got, want)
		}
	}
}

func TestNobodyAnswers(t *testing.T) {
	has := []Given{{Card: "eth0", Address: eth.Address, Server: netip.MustParseAddr("10.0.0.1")}}
	r, _ := find(t, Find{}, has, always())
	if got := codes(r.Findings); got != "none given" {
		t.Error(got)
	}
	r, _ = find(t, Find{Known: []netip.Addr{netip.MustParseAddr("10.0.0.2")}}, has, always())
	if got := codes(r.Findings); got != "givenByStranger none" {
		t.Error(got)
	}
	// One card where nobody answers beside one where somebody does is no trouble.
	r, _ = find(t, Find{}, nil, always(), always(answer{"10.0.0.1", home()}))
	if got := codes(r.Findings); got != "whose" || r.Offers[0].Card != "eth1" {
		t.Error(got)
	}
}

func TestANewcomerAsksAsNobodyKnown(t *testing.T) {
	_, nets := find(t, Find{Newcomer: true}, nil, always())
	mac := nets[0].asked[0][28:34]
	if bytes.Equal(mac, testMAC) || mac[0]&3 != 2 || !bytes.Equal(mac, nets[0].asked[1][28:34]) {
		t.Errorf("% x", mac)
	}
}

func TestAPortThatIsNotGivenIsSaid(t *testing.T) {
	denied := &net.OpError{Op: "listen", Err: os.NewSyscallError("bind", syscall.EACCES)}
	r, err := Find{For: 50 * time.Millisecond}.run(context.Background(), []Card{eth}, []Given{{Card: "eth0", Address: eth.Address, Server: netip.MustParseAddr("10.0.0.1")}},
		func(Card) (net.PacketConn, error) { return nil, denied }, nil, nil)
	if err != nil || r.Cards[0].Error == "" {
		t.Fatal(err, r)
	}
	want := "noRight given"
	if !r.Cards[0].Denied { // elsewhere than on Linux, no port is kept
		want = "given"
	}
	if got := codes(r.Findings); got != want {
		t.Error(got)
	}
}

// The system may take its time to refuse the port of a second card, and the first one has
// answers by then, which are given out with all the cards: what the race detector sees.
func TestACardThatIsRefusedLateIsSaidWithTheOffersOfAnother(t *testing.T) {
	first := &network{in: make(chan []byte, 200), from: make(chan string, 200), closed: make(chan struct{}), answer: always(answer{"10.0.0.1", home()})}
	other := eth
	other.Name = "eth1"
	open := func(c Card) (net.PacketConn, error) {
		if c.Name == "eth0" {
			return first, nil
		}
		time.Sleep(50 * time.Millisecond) // and nothing that would put the two in order
		return nil, errors.New("not now")
	}
	r, err := Find{For: 150 * time.Millisecond}.run(context.Background(), []Card{eth, other}, nil, open, nil, nil)
	if err != nil || len(r.Offers) != 1 || r.Cards[1].Error == "" {
		t.Error(err, r)
	}
}

func TestItIsStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	n := &network{in: make(chan []byte), from: make(chan string), closed: make(chan struct{}), answer: always()}
	time.AfterFunc(50*time.Millisecond, cancel)
	start := time.Now()
	r, err := Find{For: 30 * time.Second}.run(ctx, []Card{eth}, nil, func(Card) (net.PacketConn, error) { return n, nil }, nil, nil)
	if err != nil || !r.Stopped || time.Since(start) > 20*time.Second {
		t.Error(err, r.Stopped, time.Since(start))
	}
}

func TestTheLeaseIsReadAsTheSystemsWriteIt(t *testing.T) {
	at := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	want := Given{"en0", netip.MustParsePrefix("192.168.1.80/24"), netip.MustParseAddr("192.168.1.254"), at.Add(12 * time.Hour)}
	g, ok := networkd("en0", "# This is private data. Do not parse.\nADDRESS=192.168.1.80\nNETMASK=255.255.255.0\nROUTER=192.168.1.254\nSERVER_ADDRESS=192.168.1.254\nT1=21600\nLIFETIME=43200\nDNS=192.168.1.254\n", at)
	if !ok || g != want {
		t.Error(g, ok)
	}
	want.Until = time.Time{}
	g, ok = packet("en0", `op = BOOTREPLY
htype = 1
flags = 0x0
hlen = 6
ciaddr = 0.0.0.0
yiaddr = 192.168.1.80
siaddr = 192.168.1.254
chaddr = 0:1:2:3:4:5
options:
Options count is 9
dhcp_message_type (uint8): ACK 0x5
server_identifier (ip): 192.168.1.254
lease_time (uint32): 0xa8c0
subnet_mask (ip): 255.255.255.0
router (ip_mult): {192.168.1.254}
end (none):
`)
	if !ok || g != want {
		t.Error(g, ok)
	}
	if _, ok := packet("en0", ""); ok {
		t.Error("an address nobody gave")
	}
}
