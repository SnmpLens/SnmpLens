package server

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/dhcp"
	"SnmpLens/pkg/dnscheck"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/syslog"
	"SnmpLens/pkg/tlscheck"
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

// pathTo is the way to a host, by ICMP or to a port.
func pathTo(target string, port int) network.PathRequest {
	q := network.PathRequest{Target: target, Over: network.PathICMP, Rounds: 1, Every: time.Second}
	if port > 0 {
		q.Over, q.Port = network.PathTCP, port
	}
	return q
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
	var said atomic.Int32
	if r, err := tools.CheckDNS(ctx, dnscheck.Request{Name: "www.example", Type: "A", Servers: []string{dns}, Examine: true, Zone: "example"}, func(dnscheck.Report) { said.Add(1) }); err != nil ||
		!r.Done || said.Load() == 0 || len(r.Answers) != 1 || r.Answers[0].Address != dns || r.Answers[0].Took <= 0 || len(r.Exams) != 1 ||
		!slices.Equal(r.Answers[0].Records, []dnscheck.Record{{Name: "www.example.", Type: "A", TTL: 60, Value: "192.0.2.7"}}) {
		t.Errorf("looked up %+v, %v", r, err)
	}
	// What a window from before asks.
	var old network.DNSAnswer
	if err := r.come("alice").ask("TeamLookUp", []any{network.DNSQuery{Name: "www.example", Type: "A", Server: dns}}, &old); err != nil || old.Server != dns || old.Took <= 0 ||
		!slices.Equal(old.Records, []network.DNSRecord{{Name: "www.example.", Type: "A", TTL: 60, Value: "192.0.2.7"}}) {
		t.Errorf("looked up as before %+v, %v", old, err)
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
	case <-time.After(30 * time.Second):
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
	followed, over := aPath(t, tools, "localhost", open)
	aPath(t, tools, "127.0.0.1", open)
	if c, err := tools.From(ctx); err != nil || c.Path.Largest {
		for _, target := range []string{"127.0.0.1", "localhost"} {
			if l, err := tools.Largest(ctx, target, func(network.PathLargest) {}); err != nil || l.Octets < 1500 {
				t.Errorf("the largest packet to %s: %+v, %v", target, l, err)
			}
		}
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
		"tool.scan":   {"127.0.0.1", "10.0.0.0/8", "127.0.0.1, TCP " + ports},
		"tool.lookUp": {"www.example A @" + dns, "www.example A @" + dns + ", server examined, zone example"}, "tool.wake": {"00:11:22:33:44:55 → " + to},
	} {
		if got := of(what); !slices.Equal(got, want) {
			t.Errorf("%s is written of %q, not %q", what, got, want)
		}
	}
	pings, ways := []string{"localhost, TCP " + strconv.Itoa(open)}, []string{followed}
	if network.PathOffered().Largest {
		pings = append([]string{"localhost"}, pings...) // the last first
	}
	if runtime.GOOS == "linux" {
		ways = append([]string{"localhost"}, ways...)
	}
	for what, want := range map[string][]string{"tool.ping": pings, "tool.trace": ways} {
		if got := of(what); !slices.Equal(got, want) {
			t.Errorf("%s is written of %q, not %q, over %s", what, got, want, over)
		}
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

// aPath follows the way to this computer from the server, and gives what is written of it.
func aPath(t *testing.T, tools app.NetTools, target string, open int) (about, over string) {
	t.Helper()
	offered := network.PathOffered().Over
	q := network.PathRequest{Target: target, Over: offered[len(offered)-1], Rounds: 2, Every: network.MinPathEvery}
	if about = target; q.Over == network.PathTCP {
		q.Port, about = open, target+", TCP "+strconv.Itoa(open)
	}
	tally := network.NewPathTally(q)
	if err := tools.Path(t.Context(), q, tally.Take); err != nil {
		t.Fatalf("the way to %s: %v", target, err)
	}
	if r := tally.Report(); r.End != 1 || r.Rounds != 2 || r.Reached != 2 || len(r.Found) == 0 || r.At.IsZero() {
		t.Errorf("the way to %s over %s: %+v", target, q.Over, r)
	}
	return about, q.Over
}

// Who has what leave from the server.
func TestWhatLeavesFromTheServerIsForWhoeverMay(t *testing.T) {
	t.Parallel()
	r := withTools(t, map[string]accounts.Rights{"alice": {Role: operator}, "bob": {Role: reader},
		"dora": {Role: operator, Writes: true, Groups: []string{"g-here"}}})
	open, _ := listening(t)
	ping := func(target string) []any { return []any{tcpPing(target, open, 1)} }
	any1 := map[string][]any{
		"TeamLookUp": {network.DNSQuery{Name: "x", Type: "A", Server: "127.0.0.1:1"}}, "TeamCheckDNS": {dnscheck.Request{Name: "x", Type: "A", Servers: []string{"127.0.0.1:1"}}}, "TeamWake": {"00:11:22:33:44:55", "127.0.0.1:9"},
		"TeamPing": ping("127.0.0.1"), "TeamTrace": {"127.0.0.1"}, "TeamPath": {pathTo("127.0.0.1", 0)}, "TeamLargest": {"127.0.0.1"}, "TeamScan": {app.IPScanRequest{Addresses: "127.0.0.1"}}, "TeamTry": {[]string{"127.0.0.1"}},
		"TeamAskTime": {ntp.Request{Server: "127.0.0.1:1"}}, "TeamCheckNTS": {ntp.NTSRequest{Server: "127.0.0.1:1"}},
		"TeamTrySyslog": {syslog.Try{To: "udp://127.0.0.1:1", Lines: 1}},
		"TeamFindDHCP":  {dhcp.Find{For: 1}},
		"TeamLoadTime":  {ntp.Load{Server: "127.0.0.1:1", What: ntp.LoadTime, Rate: 1, Seconds: 1}},
		"TeamCheckTLS":  {tlscheck.Request{Server: "127.0.0.1:1"}},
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
	if err := dora.ask("DevicePath", []any{pathTo("127.0.0.1", 0)}); !errors.Is(err, team.NotYours) {
		t.Errorf("the way to one of dora's, followed: %v", err)
	}
	if err := bob.ask("DevicePath", []any{pathTo("127.0.0.1", open)}); !errors.Is(err, team.NotYours) {
		t.Errorf("a port tried by a reader who follows the way to it: %v", err)
	}
	if err := bob.ask("DevicePath", []any{pathTo("127.0.0.1", 0)}); err != nil && slices.Contains(network.PathOffered().Over, network.PathICMP) {
		t.Errorf("the way to a device bob sees: %v", err)
	}
	for _, c := range []*caller{alice, bob, dora} {
		if err := c.ask("DeviceLargest", []any{"localhost"}); !errors.Is(err, team.NotListed) {
			t.Errorf("the largest packet to what is no target: %v", err)
		}
	}
	if err := dora.ask("DeviceLargest", []any{"127.0.0.1"}); network.PathOffered().Largest && err != nil {
		t.Errorf("the largest packet to one of dora's: %v", err)
	}
	for what, change := range map[string]func(*network.PathRequest){
		"without a pause":  func(q *network.PathRequest) { q.Every = 0 },
		"a million times":  func(q *network.PathRequest) { q.Rounds = 1e6 },
		"over what is not": func(q *network.PathRequest) { q.Over = "sctp" },
	} {
		q := pathTo("127.0.0.1", 0)
		if change(&q); alice.ask("DevicePath", []any{q}) == nil {
			t.Errorf("a way is followed %s", what)
		}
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

// A time server is asked from the server, and what is written of it has no key. A load is
// an administrator's.
func TestATimeServerIsAskedFromTheServer(t *testing.T) {
	t.Parallel()
	r := withTools(t, map[string]accounts.Rights{"alice": {Role: operator}, "root": {Role: accounts.Admin}})
	key := &ntp.Key{ID: 7, Kind: "SHA256", Octets: []byte("not to be written")}
	clock, err := ntp.Serve(t.Context(), ntp.Serving{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	defer clock.Close()
	at := clock.Addr().String()
	alice := r.come("alice")
	parts, report := 0, ntp.Report{}
	if err := alice.Call(t.Context(), func(json.RawMessage) { parts++ }, "TeamAskTime", []any{ntp.Request{Server: at, Readings: 2, Every: 100 * time.Millisecond, Key: key}}, &report); err != nil {
		t.Fatal(err)
	}
	if !report.Done || report.Best() == nil || report.Key == nil || !report.Key.Signed || parts == 0 {
		t.Errorf("%d parts, then %+v", parts, report)
	}
	load := []any{ntp.Load{Server: at, What: ntp.LoadTime, Rate: 50, Seconds: 1}}
	if err := alice.ask("TeamLoadTime", load); !errors.Is(err, team.NotYours) {
		t.Errorf("an operator loads a server: %v", err)
	}
	var loaded ntp.LoadReport
	if err := r.come("root").ask("TeamLoadTime", load, &loaded); err != nil || loaded.Total().Answered == 0 {
		t.Errorf("%+v, %v", loaded, err)
	}
	for what, want := range map[string]string{"tool.time": at + ", SHA256 key 7", "tool.load": at + ", time, 50 a second for 1 s"} {
		if got := written(t, r.record, func(d Done) bool { return d.What == what && d.Code == "" }); len(got) != 1 || got[0].About != want {
			t.Errorf("%s is written as %+v", what, got)
		}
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

// A certificate is looked at from the server, and what is written says of which one, without
// the password that somebody left in the address.
func TestACertificateIsLookedAtFromTheServer(t *testing.T) {
	t.Parallel()
	r := withTools(t, map[string]accounts.Rights{"alice": {Role: operator}})
	web := httptest.NewUnstartedServer(http.NotFoundHandler())
	web.Config.ErrorLog = log.New(io.Discard, "", 0)
	web.StartTLS()
	defer web.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: web.Certificate().Raw}))
	at := web.Listener.Addr().String()
	parts, report := 0, tlscheck.Report{}
	q := tlscheck.Request{Server: "https://me:hidden@" + at + "/", Name: "example.com", CA: ca}
	if err := r.come("alice").Call(t.Context(), func(json.RawMessage) { parts++ }, "TeamCheckTLS", []any{q}, &report); err != nil {
		t.Fatal(err)
	}
	if !report.Done || parts == 0 || report.Certificate == nil || report.Certificate.Trusted == "" || report.Certificate.PEM() != ca {
		t.Errorf("%d parts, then %+v", parts, report)
	}
	want := strings.Replace(at, ":", " port ", 1)
	if got := written(t, r.record, func(d Done) bool { return d.What == "tool.tls" && d.Code == "" }); len(got) != 1 || got[0].About != want {
		t.Errorf("written as %+v", got)
	}
}
