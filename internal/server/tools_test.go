package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/network"
)

// elsewhere is a target of the servers below that nothing here is sent to.
const elsewhere = "192.0.2.10"

// withTools is a server whose targets are this computer, of the group "here", and another.
func withTools(t *testing.T, people map[string]accounts.Rights) *served {
	t.Helper()
	r := serve(t, people)
	r.targets("public", "127.0.0.1:1161 # here\n"+elsewhere+" # elsewhere")
	if err := r.life.ChangeTargets(func(b *app.TargetBook) error {
		b.Groups = append(b.Groups, app.TargetGroup{ID: "g-here", Name: "Here"})
		b.Assignments = map[string]string{"127.0.0.1:1161": "g-here"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return r
}

// listening is a port of this computer that takes connections, and one that does not.
func listening(t *testing.T) (open, closed int) {
	t.Helper()
	port := func(l net.Listener) int { return l.Addr().(*net.TCPAddr).Port }
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	other.Close()
	return port(l), port(other)
}

// heardOn is a socket of this computer, and what comes to it.
func heardOn(t *testing.T, answer func(question []byte) []byte) (address string, got chan []byte) {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	got = make(chan []byte, 16)
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := c.ReadFrom(buf)
			if err != nil {
				return
			}
			got <- bytes.Clone(buf[:n])
			if answer != nil {
				_, _ = c.WriteTo(answer(buf[:n]), from)
			}
		}
	}()
	return c.LocalAddr().String(), got
}

func tcpPing(target string, port, count int) network.PingOptions {
	return network.PingOptions{Target: target, Port: port, Count: count, Interval: network.MinPingInterval, Timeout: time.Second}
}

// A window has them leave from its server: what they find comes as it is found, a device is
// pinged with nothing written down, and the rest is, with what it was about.
func TestTheToolsLeaveFromTheServer(t *testing.T) {
	t.Parallel()
	r := withTools(t, map[string]accounts.Rights{"alice": {Role: operator}})
	alice := r.window("alice", nil)
	open, closed := listening(t)
	tools, ctx := alice.NetTools(false), t.Context()

	for _, target := range []string{"127.0.0.1", "localhost"} { // a target's, and an address that is none's
		var replies []network.PingReply
		if err := tools.Ping(ctx, tcpPing(target, open, 2), func(p network.PingReply) { replies = append(replies, p) }); err != nil ||
			len(replies) != 2 || !replies[0].Answered() || !replies[1].Answered() || replies[1].Seq != 2 {
			t.Errorf("%s is pinged: %+v, %v", target, replies, err)
		}
	}

	ports := strconv.Itoa(open) + "," + strconv.Itoa(closed)
	var mu sync.Mutex
	var found []ipscan.Host
	done := 0
	rep, err := tools.ScanIPs(ctx, app.IPScanRequest{Addresses: "127.0.0.1", Ports: ports, Timeout: time.Second},
		func(h ipscan.Host) { mu.Lock(); found = append(found, h); mu.Unlock() },
		func(n, _ int) { mu.Lock(); done = n; mu.Unlock() })
	if err != nil || rep.Total != 1 || rep.Scanned != 1 || rep.Stopped || len(rep.Hosts) != 1 || len(found) != 1 || done != 1 {
		t.Fatalf("scanned %+v, told %+v and %d: %v", rep, found, done, err)
	}
	for _, h := range []ipscan.Host{rep.Hosts[0], found[0]} {
		if h.Addr != netip.MustParseAddr("127.0.0.1") || !slices.Equal(h.Ports, []int{open}) {
			t.Errorf("found %+v", h)
		}
	}
	if _, err := tools.ScanIPs(ctx, app.IPScanRequest{Addresses: "10.0.0.0/8"}, nil, nil); err == nil || !strings.Contains(err.Error(), "65536") {
		t.Errorf("a network too large: %v", err)
	}

	dns, _ := heardOn(t, func(q []byte) []byte {
		var m dnsmessage.Message
		if m.Unpack(q) != nil {
			return nil
		}
		m = dnsmessage.Message{Header: dnsmessage.Header{ID: m.ID, Response: true}, Questions: m.Questions, Answers: []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: m.Questions[0].Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60},
			Body:   &dnsmessage.AResource{A: [4]byte{192, 0, 2, 7}}}}}
		b, _ := m.Pack()
		// Long enough for a clock that goes by steps, as Windows' does, to see it.
		time.Sleep(20 * time.Millisecond)
		return b
	})
	if a, err := tools.LookUp(ctx, network.DNSQuery{Name: "www.example", Type: "A", Server: dns}); err != nil || a.Server != dns || a.Took <= 0 ||
		!slices.Equal(a.Records, []network.DNSRecord{{Name: "www.example.", Type: "A", TTL: 60, Value: "192.0.2.7"}}) {
		t.Errorf("looked up %+v, %v", a, err)
	}
	to, packets := heardOn(t, nil)
	if sent, err := tools.Wake(ctx, "00:11:22:33:44:55", to); err != nil || !slices.Equal(sent, []string{"127.0.0.1"}) {
		t.Errorf("woken by %v, %v", sent, err)
	}
	select {
	case p := <-packets:
		if len(p) != 102 {
			t.Errorf("a packet of %d", len(p))
		}
	case <-time.After(5 * time.Second):
		t.Error("nothing was sent")
	}
	if c, err := tools.From(ctx); err != nil || c.DontFragment != network.DontFragmentSupported {
		t.Errorf("the server says of itself %+v, %v", c, err)
	}
	loopback := netip.MustParseAddr("127.0.0.1")
	if names := alice.NameMachines(ctx, []netip.Addr{loopback}); len(names) != 1 {
		t.Errorf("the names %v", names)
	}
	if err := alice.TryMachines(ctx, []netip.Addr{loopback}, func(ipscan.Host) {}); err != nil {
		t.Errorf("a machine is tried: %v", err)
	}
	if runtime.GOOS == "linux" { // no program is needed for it
		for _, target := range []string{"127.0.0.1", "localhost"} {
			var hops []network.TracerouteHop
			if err := tools.Trace(ctx, target, func(h network.TracerouteHop) { hops = append(hops, h) }); err != nil || len(hops) != 1 {
				t.Errorf("the way to %s: %+v, %v", target, hops, err)
			}
		}
	}

	of := func(what string) (about []string) {
		for _, d := range written(t, r.record, func(d Done) bool { return d.What == what && d.Who == "alice" }) {
			about = append(about, d.About)
		}
		return about
	}
	for what, want := range map[string][]string{
		"tool.ping": {"localhost, TCP " + strconv.Itoa(open)}, "tool.scan": {"127.0.0.1", "10.0.0.0/8", "127.0.0.1, TCP " + ports},
		"tool.lookUp": {"www.example A @" + dns}, "tool.wake": {"00:11:22:33:44:55 → " + to},
	} {
		if got := of(what); !slices.Equal(got, want) {
			t.Errorf("%s is written of %q, not %q", what, got, want)
		}
	}
	if got := of("tool.trace"); runtime.GOOS == "linux" && !slices.Equal(got, []string{"localhost"}) {
		t.Errorf("the ways that are written: %q", got)
	}

	// From this computer, the server is asked nothing.
	r.stop()
	eventually(t, "the server is gone", func() bool { return !alice.Team().Connected })
	replies := 0
	if err := alice.NetTools(true).Ping(ctx, tcpPing("localhost", open, 1), func(network.PingReply) { replies++ }); err != nil || replies != 1 {
		t.Errorf("from this computer: %d, %v", replies, err)
	}
	if err := tools.Ping(ctx, tcpPing("localhost", open, 1), func(network.PingReply) {}); !errors.Is(err, team.Away) {
		t.Errorf("from a server that is gone: %v", err)
	}
}

// Who has what leave from the server.
func TestWhatLeavesFromTheServerIsForWhoeverMay(t *testing.T) {
	t.Parallel()
	r := withTools(t, map[string]accounts.Rights{"alice": {Role: operator}, "bob": {Role: reader},
		"dora": {Role: operator, Writes: true, Groups: []string{"g-here"}}})
	open, _ := listening(t)
	ping := func(target string) []any { return []any{tcpPing(target, open, 1)} }
	any1 := map[string][]any{
		"TeamPing": ping("127.0.0.1"), "TeamTrace": {"127.0.0.1"}, "TeamScan": {app.IPScanRequest{Addresses: "127.0.0.1"}}, "TeamTry": {[]string{"127.0.0.1"}},
		"TeamLookUp": {network.DNSQuery{Name: "x", Type: "A", Server: "127.0.0.1:1"}}, "TeamWake": {"00:11:22:33:44:55", "127.0.0.1:9"},
	}
	for _, who := range []string{"bob", "dora"} {
		c := r.come(who)
		// Which ports of a device are open is an operator's to try.
		if err := c.ask("DevicePing", ping("127.0.0.1")); who == "dora" && err != nil || who == "bob" && !errors.Is(err, team.NotYours) {
			t.Errorf("%s tries a port of a device they see: %v", who, err)
		}
		// Whether this computer may send an echo is not what is asked.
		if err := c.ask("DevicePing", []any{network.PingOptions{Target: "127.0.0.1", Count: 1, Interval: time.Second, Timeout: time.Second, Size: network.DefaultPingSize}}); errors.Is(err, team.NotYours) || errors.Is(err, team.NotListed) {
			t.Errorf("%s pings a device they see: %v", who, err)
		}
		for method, params := range any1 {
			if err := c.ask(method, params); !errors.Is(err, team.NotYours) {
				t.Errorf("%s by %s: %v", method, who, err)
			}
		}
	}
	alice, bob, dora := r.come("alice"), r.come("bob"), r.come("dora")
	for _, target := range []string{"192.0.2.11", "localhost", "127.0.0.1.example", ""} {
		for _, c := range []*caller{alice, bob, dora} {
			o := network.PingOptions{Target: target, Count: 1, Interval: time.Second, Timeout: time.Second, Size: network.DefaultPingSize}
			if err := c.ask("DevicePing", []any{o}); !errors.Is(err, team.NotListed) {
				t.Errorf("%q is pinged as a target: %v", target, err)
			}
		}
	}
	// Of another group: neither the device, nor what is on the way to one of theirs, nor the
	// names of what there is, nor where the server is.
	if err := dora.ask("DevicePing", ping(elsewhere)); !errors.Is(err, team.NotListed) {
		t.Errorf("a device dora does not see: %v", err)
	}
	if err := dora.ask("DeviceTrace", []any{"127.0.0.1"}); !errors.Is(err, team.NotYours) {
		t.Errorf("the way to one of dora's: %v", err)
	}
	if err := dora.ask("TeamNames", []any{[]string{"127.0.0.1"}}); !errors.Is(err, team.NotYours) {
		t.Errorf("the names, for dora: %v", err)
	}
	// A reader is given those of one's own networks, and the DNS is asked nothing of the others.
	given := map[string][]string{}
	if err := bob.Call(t.Context(), func(raw json.RawMessage) {
		if err := json.Unmarshal(raw, &given); err != nil {
			t.Error(err)
		}
	}, "TeamNames", []any{[]string{"192.0.2.77", "2001:db8::7", "nothing"}}); err != nil {
		t.Errorf("the names, for bob: %v", err)
	}
	if want := map[string][]string{"192.0.2.77": nil, "2001:db8::7": nil, "nothing": nil}; !maps.EqualFunc(given, want, slices.Equal) {
		t.Errorf("the names bob is given: %v", given)
	}
	var c app.ToolsComputer
	if err := dora.ask("TeamTools", nil, &c); err != nil || c.Network != "" {
		t.Errorf("dora is told of %+v, %v", c, err)
	}

	// What is asked is held to the bounds a window's form has.
	for what, o := range map[string]network.PingOptions{
		"without a pause": {Target: "127.0.0.1", Port: open, Count: 1, Timeout: time.Second},
		"for an hour":     {Target: "127.0.0.1", Port: open, Count: 1, Interval: time.Second, Timeout: time.Hour},
		"a million times": {Target: "127.0.0.1", Port: open, Count: 1e6, Interval: time.Second, Timeout: time.Second},
	} {
		if err := alice.ask("DevicePing", []any{o}); err == nil {
			t.Errorf("pinged %s", what)
		}
	}
	many := make([]string, 2000)
	for i := range many {
		many[i] = "127.0.0.1"
	}
	if err := alice.ask("TeamNames", []any{many}); err == nil {
		t.Error("two thousand names at once")
	}
}

// One person has so many of them under way, from all their computers together, and those of
// a window that goes, or that stops one, are over.
func TestSoManyToolsAtOnce(t *testing.T) {
	t.Parallel()
	r := withTools(t, map[string]accounts.Rights{"alice": {Role: operator}, "bob": {Role: operator}})
	open, _ := listening(t)
	forever := []any{tcpPing("127.0.0.1", open, 0)}
	begin := func(c *caller) (stop func()) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		first := make(chan struct{})
		var once sync.Once
		over := make(chan error, 1)
		go func() {
			over <- c.Call(ctx, func(json.RawMessage) { once.Do(func() { close(first) }) }, "DevicePing", forever)
		}()
		select {
		case <-first:
		case err := <-over:
			t.Fatalf("it does not begin: %v", err)
		}
		return cancel
	}
	one, other, bob := r.come("alice"), r.come("alice"), r.come("bob")
	var stops []func()
	for range 5 {
		stops = append(stops, begin(one))
	}
	for range 3 {
		stops = append(stops, begin(other))
	}
	for _, c := range []*caller{one, other} {
		if err := c.ask("DevicePing", []any{tcpPing("127.0.0.1", open, 1)}); !errors.Is(err, team.Busy) {
			t.Errorf("a ninth: %v", err)
		}
	}
	if err := bob.ask("DevicePing", []any{tcpPing("127.0.0.1", open, 1)}); err != nil {
		t.Errorf("another person's: %v", err)
	}
	again := func(what string) {
		t.Helper()
		eventually(t, what, func() bool {
			return other.ask("DevicePing", []any{tcpPing("127.0.0.1", open, 1)}) == nil
		})
	}
	stops[7]()
	again("one that is stopped leaves its place")
	stops[7] = begin(other)
	one.Close()
	again("those of a window that goes leave theirs")
	for _, stop := range stops {
		stop()
	}
}
