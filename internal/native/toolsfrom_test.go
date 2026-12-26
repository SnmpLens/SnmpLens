package native

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/network"
)

// fakeTools are the tools that leave from this computer, or from the server: what is
// asked of the server is noted so.
type fakeTools struct {
	*fakeNetwork
	own bool
}

func (f *fakeNetwork) NetTools(own bool) app.NetTools { return fakeTools{f, own} }

func (f fakeTools) note(s string) {
	if !f.own {
		s = "server: " + s
	}
	f.fakeNetwork.note(s)
}

// From is on another network for the server, whose system sends no echo that must not be
// cut in pieces.
func (f fakeTools) From(context.Context) (app.ToolsComputer, error) {
	if !f.own {
		return app.ToolsComputer{Network: "10.9.0.0/24"}, nil
	}
	return app.ToolsComputer{Network: "10.0.0.0/24", DontFragment: network.DontFragmentSupported}, nil
}

// Ping answers as a host behind a narrow link does: echoes answered and
// lost, one too big for it, or a port open; until stopped, an echo every
// few milliseconds.
func (f fakeTools) Ping(ctx context.Context, o network.PingOptions, each func(network.PingReply)) error {
	how := "icmp " + strconv.Itoa(o.Size)
	if o.DontFragment {
		how += " df"
	}
	if o.Port > 0 {
		how = "tcp/" + strconv.Itoa(o.Port)
	}
	f.note("ping " + o.Target + " " + how + " x" + strconv.Itoa(o.Count) + " " + o.Interval.String() + " " + o.Timeout.String())
	if f.netErr != nil {
		return f.netErr
	}
	if o.Count == 0 {
		for n := 1; ; n++ {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(5 * time.Millisecond):
			}
			each(network.PingReply{Seq: n, Status: network.PingAnswered, From: o.Target, RttMs: 1})
		}
	}
	if o.Port > 0 {
		each(network.PingReply{Seq: 1, Status: network.PingAnswered, From: o.Target, RttMs: 3.5})
		each(network.PingReply{Seq: 2, Status: network.PingRefused, From: o.Target, RttMs: 0.25})
		return nil
	}
	// The loss is said when its timeout passes, after the next echo's reply.
	each(network.PingReply{Seq: 1, Status: network.PingAnswered, From: o.Target, RttMs: 2, TTL: 64, Bytes: o.Size + 8})
	each(network.PingReply{Seq: 3, Status: network.PingAnswered, From: o.Target, RttMs: 4, TTL: 64, Bytes: o.Size + 8})
	each(network.PingReply{Seq: 2, Status: network.PingLost})
	each(network.PingReply{Seq: 4, Status: network.PingFailed, TooBig: true, Err: "message too long"})
	return nil
}

// Trace gives two hops, the second of which says nothing.
func (f fakeTools) Trace(ctx context.Context, target string, each func(network.TracerouteHop)) error {
	f.note("trace " + target)
	each(network.TracerouteHop{Hop: 1, IP: "10.0.0.254", RTT1: "1 ms", RTT2: "1 ms", RTT3: "2 ms"})
	if f.ipHold != nil {
		<-ctx.Done()
		return nil
	}
	each(network.TracerouteHop{Hop: 2, Timeout: true, RTT1: "*", RTT2: "*", RTT3: "*"})
	return f.netErr
}

// ScanIPs answers as a small network does: the core echoes and has SSH and
// HTTPS open, the printer answers on 80 alone, the scan is told each as it
// answers and how far it got. A cancelled scan stops at once.
func (f fakeTools) ScanIPs(ctx context.Context, req app.IPScanRequest, found func(ipscan.Host), progress func(done, total int)) (ipscan.Report, error) {
	f.note("ipscan " + req.Addresses + " " + req.Ports + " " + req.Timeout.String() + " " + map[bool]string{true: "names", false: "-"}[req.Names])
	if f.netErr != nil {
		return ipscan.Report{}, f.netErr
	}
	if f.ipHold != nil {
		<-ctx.Done()
		return ipscan.Report{Total: 254, Scanned: 3, Stopped: true}, nil
	}
	hosts := []ipscan.Host{
		{Addr: netip.MustParseAddr("10.0.0.1"), IP: "10.0.0.1", Echoed: true, RTT: 2 * time.Millisecond, TTL: 64, Ports: []int{22, 443}, Name: "core.example"},
		{Addr: netip.MustParseAddr("10.0.0.20"), IP: "10.0.0.20", Ports: []int{80}},
	}
	for i := len(hosts) - 1; i >= 0; i-- {
		found(hosts[i])
	}
	progress(3, 3)
	hosts[0].MAC = "00:11:22:33:44:55"
	return ipscan.Report{Hosts: hosts, Scanned: 3, Total: 3, EchoError: f.echoErr}, nil
}

// LookUp answers as a resolver does: two records, a name that does not
// exist, or nothing until it is stopped.
func (f fakeTools) LookUp(ctx context.Context, q network.DNSQuery) (network.DNSAnswer, error) {
	f.note("dns " + q.Name + " " + q.Type + " " + q.Server)
	switch {
	case f.netErr != nil:
		return network.DNSAnswer{}, f.netErr
	case q.Name == "silent.example":
		<-ctx.Done()
		return network.DNSAnswer{}, ctx.Err()
	case q.Name == "nobody.example":
		return network.DNSAnswer{Question: "nobody.example.", Type: q.Type, Server: "192.0.2.53:53", Code: "NXDOMAIN", Authoritative: true,
			Authority: []network.DNSRecord{{Name: "example.", Type: "SOA", TTL: 60, Value: "ns1.example. root.example. 1 2 3 4 5"}}}, nil
	}
	return network.DNSAnswer{Question: q.Name + ".", Type: q.Type, Server: "192.0.2.53:53", Code: "NOERROR", Took: 12 * time.Millisecond,
		Records: []network.DNSRecord{{Name: q.Name + ".", Type: "CNAME", TTL: 3600, Value: "web.example."}, {Name: "web.example.", Type: "A", TTL: 95, Value: "192.0.2.7"}}}, nil
}

func (f fakeTools) Wake(_ context.Context, mac, to string) ([]string, error) {
	f.note("wake " + mac + " " + to)
	if f.netErr != nil {
		return nil, f.netErr
	}
	return []string{"192.168.1.255", "10.0.0.255"}, nil
}

// A ping says its statistics, the loss in red; a traceroute lists its hops as they come,
// is stopped with what it found, and says why it failed.
func TestAPingAndATracerouteAreRun(t *testing.T) {
	s := openNetwork(t, netPing)
	p := &s.u.network
	p.ping.target.SetText("10.0.0.1")
	s.push(&p.ping.run)
	s.settle("the ping", func() bool { return !p.ping.running && len(p.ping.replies) == 4 })
	if got := p.ping.tally.Result(""); got.Sent != 4 || got.Received != 2 || got.LossPercent != 50 {
		t.Errorf("pinged %+v", got)
	}

	p.view.Selected = netTraceroute
	s.frame()
	p.trace.target.SetText("8.8.8.8")
	s.push(&p.trace.run)
	s.settle("the traceroute", func() bool { return !p.trace.running && len(p.trace.hops) == 2 })
	s.frame()
	s.wants("10.0.0.254", "*")
	if drawn := s.drawn(); strings.Contains(drawn, "From:") || strings.Contains(drawn, "From this computer") {
		t.Errorf("a window alone says where from:\n%s", drawn)
	}

	s.app.ipHold = make(chan struct{})
	s.said = nil
	s.push(&p.trace.run)
	s.settle("the first hop", func() bool { return len(p.trace.hops) == 1 })
	s.frame()
	s.wants("Tracing...", "Stop")
	s.push(&p.trace.stop)
	s.settle("the stop", func() bool { return !p.trace.running })
	if len(p.trace.hops) != 1 || len(s.said) > 0 {
		t.Errorf("stopped with %+v, saying %q", p.trace.hops, s.said)
	}

	s.app.ipHold, s.app.netErr = nil, errors.New("no route")
	s.push(&p.trace.run)
	if said := s.settle("a failure", func() bool { return len(s.said) > 0 }); said[0] != "Traceroute failed: no route" {
		t.Errorf("said %q", said)
	}
}

// lastCall is what was last asked of the network.
func (s *shell) lastCall() string {
	calls := s.app.netCalls()
	if len(calls) == 0 {
		return ""
	}
	return calls[len(calls)-1]
}

// In a team's window the tools leave from the server, and from this computer when the
// person says so; what is shown says where it was found from.
func TestTheToolsLeaveFromTheServerOrFromHere(t *testing.T) {
	s := openNetwork(t, netPing)
	s.as(accounts.Operator)
	p := &s.u.network
	s.settle("the server", func() bool { return p.from.known[fromServer] != nil })
	s.frame()
	s.wants("From:", "The server")
	if strings.Contains(s.drawn(), "Don't fragment") {
		t.Error("the server's system sends no echo that must not be fragmented, and the box is there")
	}
	p.ping.target.SetText("8.8.8.8")
	p.ping.df.Value = true
	s.push(&p.ping.run)
	s.settle("the ping", func() bool { return !p.ping.running && len(p.ping.replies) == 4 })
	if got := s.lastCall(); got != "server: ping 8.8.8.8 icmp 56 x4 1s 2s" {
		t.Errorf("asked %q", got)
	}
	s.frame()
	s.wants("From the server")

	p.from.pick.Choose(fromHere)
	s.frame()
	s.wants("From the server") // the ping that is shown
	s.settle("this computer", func() bool { return p.from.known[fromHere] != nil })
	s.push(&p.ping.run)
	s.settle("the ping", func() bool { return !p.ping.running && len(p.ping.replies) == 4 })
	want := "ping 8.8.8.8 icmp 56 x4 1s 2s"
	if network.DontFragmentSupported {
		want = "ping 8.8.8.8 icmp 56 df x4 1s 2s"
	}
	if got := s.lastCall(); got != want {
		t.Errorf("asked %q, want %q", got, want)
	}
	s.frame()
	s.wants("From this computer")

	// The scanner offers the network of the computer it leaves from, until one is typed.
	p.view.Selected = netIPScan
	s.frame()
	s.frame()
	if got := p.ips.addresses.Text(); got != "10.0.0.0/24" {
		t.Errorf("from here, %q is offered", got)
	}
	p.from.pick.Choose(fromServer)
	s.frame()
	s.frame()
	if got := p.ips.addresses.Text(); got != "10.9.0.0/24" {
		t.Errorf("from the server, %q is offered", got)
	}
	p.ips.addresses.SetText("10.9.1.0/29")
	p.from.pick.Choose(fromHere)
	s.frame()
	p.from.pick.Choose(fromServer)
	s.frame()
	if got := p.ips.addresses.Text(); got != "10.9.1.0/29" {
		t.Errorf("a range that was typed became %q", got)
	}
	s.push(&p.ips.scan)
	s.settle("the scan", func() bool { return p.ips.report != nil })
	if got := s.lastCall(); got != "server: ipscan 10.9.1.0/29 "+defaultScanPorts+" 1s names" {
		t.Errorf("asked %q", got)
	}
	s.frame()
	s.wants("From the server", "core.example")

	p.view.Selected = netTraceroute
	s.frame()
	p.trace.target.SetText("8.8.8.8")
	s.push(&p.trace.run)
	s.settle("the traceroute", func() bool { return !p.trace.running && len(p.trace.hops) == 2 })
	s.frame()
	s.wants("From the server", "10.0.0.254")

	p.view.Selected = netTools
	s.frame()
	p.tools.dns.name.SetText("www.example")
	s.push(&p.tools.dns.run)
	s.settle("the answer", func() bool { return p.tools.dns.answer != nil })
	s.frame()
	s.wants("From the server", "NOERROR")

	p.tools.view.Selected = toolWake
	s.frame()
	s.wants("The server's networks", "The server sends the packet")
	p.tools.wake.mac.SetText("00:11:22:33:44:55")
	s.push(&p.tools.wake.send)
	s.settle("the packet", func() bool { return s.lastCall() == "server: wake 00:11:22:33:44:55 " })
	p.from.pick.Choose(fromHere)
	s.frame()
	s.wants("This computer's networks", "one of this computer’s networks")
}

// Whoever is no operator pings the devices they see from the server, and does the rest from
// their own computer; somebody held to some groups is not told what is on the way either.
func TestWhatMayLeaveFromTheServerIsOffered(t *testing.T) {
	s := openNetwork(t, netPing)
	p := &s.u.network
	p.tools.ensure()
	p.tools.wake.list = []wakeMachine{{Name: "nas", MAC: "00:11:22:33:44:55"}}
	p.tools.dns.name.SetText("www.example")
	p.tools.wake.mac.SetText("00:11:22:33:44:55")
	const listed, other = "10.0.0.1:161", "8.8.8.8"
	type allowed struct{ pingListed, pingOther, traceListed, traceOther, rest bool }
	offered := func() (a allowed) {
		p.view.Selected = netPing
		for _, c := range []struct {
			address string
			yes     *bool
		}{{listed, &a.pingListed}, {other, &a.pingOther}} {
			p.ping.target.SetText(c.address)
			s.frame()
			*c.yes = s.shows(&p.ping.run)
		}
		p.view.Selected = netTraceroute
		for _, c := range []struct {
			address string
			yes     *bool
		}{{listed, &a.traceListed}, {other, &a.traceOther}} {
			p.trace.target.SetText(c.address)
			s.frame()
			*c.yes = s.shows(&p.trace.run)
		}
		p.view.Selected = netIPScan
		s.frame()
		rest := []bool{s.shows(&p.ips.scan)}
		p.view.Selected, p.tools.view.Selected = netTools, toolDNS
		s.frame()
		rest = append(rest, s.shows(&p.tools.dns.run))
		p.tools.view.Selected = toolWake
		s.frame()
		rest = append(rest, s.shows(&p.tools.wake.send), s.shows(p.tools.wake.wakes["00:11:22:33:44:55"]))
		a.rest = rest[0]
		for _, r := range rest {
			if r != a.rest {
				t.Errorf("some are offered and others are not: %v", rest)
			}
		}
		if !s.shows(&p.tools.wake.keep) || !s.shows(p.tools.wake.drops["00:11:22:33:44:55"]) {
			t.Error("the machines kept on this computer are its own")
		}
		return a
	}
	all := allowed{true, true, true, true, true}
	if got := offered(); got != all {
		t.Errorf("a window alone: %+v", got)
	}
	groups := func(st *app.TeamState) { st.Groups = []string{"plant"} }
	for _, c := range []struct {
		name  string
		state app.TeamState
		want  allowed
	}{
		{"an operator", atServer(accounts.Operator, nil), all},
		{"a reader", atServer(accounts.Reader, nil), allowed{pingListed: true, traceListed: true}},
		{"a reader held to a group", atServer(accounts.Reader, groups), allowed{pingListed: true}},
		{"an operator held to a group", atServer(accounts.Operator, groups), allowed{pingListed: true}},
	} {
		s.app.isAt(c.state)
		s.u.team.begun = true
		p.from.pick.Choose(fromServer)
		s.frame()
		if got := offered(); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		p.from.pick.Choose(fromHere)
		s.frame()
		if got := offered(); got != all {
			t.Errorf("%s, from their own computer: %+v", c.name, got)
		}
	}

	// Which ports of a device are open is an operator's to try.
	p.view.Selected = netPing
	p.ping.target.SetText(listed)
	p.ping.mode.Choose(pingTCP)
	for _, role := range []accounts.Role{accounts.Reader, accounts.Operator} {
		may := role == accounts.Operator
		s.app.isAt(atServer(role, groups))
		p.from.pick.Choose(fromServer)
		if s.frame(); s.shows(&p.ping.run) != may {
			t.Errorf("%s tries a port of a device from the server: %t", role, !may)
		}
		p.from.pick.Choose(fromHere)
		if s.frame(); !s.shows(&p.ping.run) {
			t.Errorf("%s tries a port from their own computer", role)
		}
	}
	p.ping.mode.Choose(pingICMP)

	// Enter in a field asks for the same, and is told why not.
	p.from.pick.Choose(fromServer)
	before := len(s.app.netCalls())
	p.ping.target.SetText(other)
	s.said = nil
	s.u.startPing()
	p.trace.target.SetText(listed)
	s.u.startTrace()
	s.u.startIPScan()
	s.u.lookUp()
	s.u.wake(p.tools.wake.list[0])
	said := s.settle("why not", func() bool { return len(s.said) == 5 })
	const only, no = "From the server, your account reaches the devices you see and nothing else. Choose “This computer” for any other address.",
		"Your account may not do this from the server. Choose “This computer” to do it from yours."
	if !slices.Equal(said, []string{only, no, no, no, no}) {
		t.Errorf("said %q", said)
	}
	if after := len(s.app.netCalls()); after != before {
		t.Errorf("%d were asked all the same", after-before)
	}
}

// A refusal of the server's is said in the window's words, and what a server that is not
// there would say of itself is asked again once it is.
func TestTheToolsSayWhyTheServerDidNot(t *testing.T) {
	s := openNetwork(t, netPing)
	s.as(accounts.Operator)
	p := &s.u.network
	s.app.netErr = team.Busy
	p.ping.target.SetText("8.8.8.8")
	s.said = nil
	s.push(&p.ping.run)
	want := "You already have as many of these running from the server as one person may. Stop one, or wait for it to end."
	if said := s.settle("the refusal", func() bool { return len(s.said) > 0 }); said[0] != "Ping failed: "+want {
		t.Errorf("said %q", said)
	}
}
