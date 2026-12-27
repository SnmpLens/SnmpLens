package native

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/dnscheck"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/tlscheck"
)

// asked is what each tool was asked, in an order of its own: they ask at once.
func (s *shell) asked() []string {
	calls := slices.Clone(s.app.netCalls())
	slices.Sort(calls)
	return calls
}

// An address typed in the list is tested by all that applies to it, at once: a line a tool,
// what nothing there answers to on one, and each line opens its tool with what was found.
func TestAnAddressIsTestedByEverything(t *testing.T) {
	s := openNetwork(t, netDiscovery)
	p := &s.u.network
	s.pressTab(tabNetwork)
	s.frame()
	p.list.find.SetText("10.0.0.1")
	s.frame()
	if p.list.at != netAll {
		t.Fatalf("an address: the arrows are on %d", p.list.at)
	}
	s.press(key.NameReturn, 0)
	all := &p.pages.all
	s.settle("everything", func() bool { return all.ask.report != nil && !all.running() })
	want := []string{"dns . NS 10.0.0.1 examine ", "dns 10.0.0.1 ALL ", "ipscan 10.0.0.1 " + app.AddressPorts + " 1s names services",
		"path 10.0.0.1 icmp 3 1s names", "ping 10.0.0.1 icmp 56 x4 200ms 2s", "snmp 10.0.0.1 own       ", "time 10.0.0.1 2",
		"tls 10.0.0.1 443 tls core.example 0"}
	if got := s.asked(); !slices.Equal(got, want) {
		t.Errorf("asked %q", got)
	}
	s.frame()
	s.wants("Name and address", "2 of 3 echoes came back", "The host answers at step", "Open ports", "22", "443: The certificate", "Time server")

	// Nothing is asked again of what is opened.
	before := len(s.app.netCalls())
	for part, there := range map[string]func() bool{
		"time": func() bool {
			return p.view == netTime && p.tools.time.ask.report != nil && p.tools.time.server.Text() == "10.0.0.1"
		},
		"snmp": func() bool { return p.view == netSNMP && p.pages.snmp.ask.report != nil },
		"name": func() bool { return p.view == netDNS && p.pages.dns.ask.report == all.ask.report.Name },
		"dns": func() bool {
			return p.view == netDNS && p.pages.dns.ask.report == all.ask.report.DNS && p.pages.dns.servers.Text() == "10.0.0.1"
		},
		"ports": func() bool { return p.view == netIPScan && p.ips.addresses.Text() == "10.0.0.1" },
		"ping":  func() bool { return p.view == netPing && p.ping.target.Text() == "10.0.0.1" },
		"path":  func() bool { return p.view == netTraceroute && p.trace.ask.report == all.ask.report.Path },
	} {
		p.view = netAll
		s.frame()
		s.push(all.lines[part])
		s.frame()
		if !there() {
			t.Errorf("%s: opened on %d", part, p.view)
		}
	}
	if n := len(s.app.netCalls()); n != before {
		t.Errorf("asked again: %q", s.app.netCalls()[before:])
	}

	// Of a certificate, nothing but that was read: its tool looks at the server.
	p.view = netAll
	s.frame()
	s.push(all.lines["tls"])
	s.settle("the server looked at", func() bool { return p.pages.tls.run.report != nil && p.pages.tls.run.cancel == nil })
	if got := s.app.netCalls()[before:]; p.view != netTLS || !slices.Equal(got, []string{"tls 10.0.0.1 443 tls  0"}) {
		t.Errorf("on %d, asked %q", p.view, got)
	}
}

// The identifiers of the person go to a target and to nobody else.
func TestNoIdentifierIsSentToAStranger(t *testing.T) {
	s := openNetwork(t, netAll)
	all := &s.u.network.pages.all
	all.target.SetText("192.0.2.77")
	s.push(&all.ask.run)
	s.settle("everything", func() bool { return all.ask.report != nil && !all.running() })
	if got := strings.Join(s.asked(), "\n"); strings.Contains(got, "snmp") {
		t.Errorf("asked %q", got)
	}
	s.frame()
	s.wants("Not one of your targets")

	// What is no address is refused before anything leaves.
	before := len(s.app.netCalls())
	all.target.SetText("not an address")
	s.push(&all.ask.run)
	s.frame()
	if len(s.app.netCalls()) != before {
		t.Error("something was asked")
	}
}

// askedTools are tools of which one fails, or answers nothing.
type askedTools struct {
	fakeTools
	silent bool
}

func (a askedTools) Ping(ctx context.Context, o network.PingOptions, each func(network.PingReply)) error {
	if !a.silent {
		return a.fakeTools.Ping(ctx, o, each)
	}
	each(network.PingReply{Seq: 1, Status: network.PingFailed, Err: "operation not permitted"})
	return nil
}

func (a askedTools) ScanIPs(_ context.Context, q app.IPScanRequest, _ func(ipscan.Host), _ func(int, int)) (ipscan.Report, error) {
	a.note("ipscan " + q.Addresses)
	return ipscan.Report{Scanned: 1, Total: 1}, nil
}

// A name is scanned at the address the DNS gives it, and one that has none is not scanned.
func TestANameIsScannedWhereItIs(t *testing.T) {
	net := &fakeNetwork{}
	same := func(err error) string { return err.Error() }
	r := app.AskAddress(t.Context(), askedTools{fakeTools{net, true}, true}, app.AddressTest{Host: "www.example", Names: true, Reason: same}, func(allReport) {})
	if !slices.Contains(net.netCalls(), "ipscan 192.0.2.7") || r.Address != "192.0.2.7" {
		t.Errorf("at %q: %q", r.Address, net.netCalls())
	}
	if w := r.Ended("ping"); w == nil || w.Error != "operation not permitted" {
		t.Errorf("an echo that could not leave: %+v", w)
	}
	net = &fakeNetwork{}
	r = app.AskAddress(t.Context(), askedTools{fakeTools{net, true}, true}, app.AddressTest{Host: "nobody.example", Names: true, Reason: same}, func(allReport) {})
	if w := r.Ended("ports"); w == nil || w.Error != app.ErrNoAddress.Error() || slices.ContainsFunc(net.netCalls(), func(c string) bool { return strings.HasPrefix(c, "ipscan") }) {
		t.Errorf("no address: %+v, %q", w, net.netCalls())
	}
	net = &fakeNetwork{netErr: errors.New("down")}
	r = app.AskAddress(t.Context(), fakeTools{net, true}, app.AddressTest{Host: "10.0.0.1", Device: "10.0.0.1", Names: true, Reason: same}, func(allReport) {})
	for _, w := range r.Went {
		if w.Error != "down" && w.Part != "tls" { // which has no port to look at
			t.Errorf("%s: %q", w.Part, w.Error)
		}
	}
	if len(r.Went) != len(allParts) {
		t.Errorf("%d parts of %d", len(r.Went), len(allParts))
	}
}

// busyTools are a server's, whose certificates are asked one too many at once: more of them
// are refused.
type busyTools struct {
	fakeTools
	most      int32
	now, over *atomic.Int32
}

func (b busyTools) ScanIPs(context.Context, app.IPScanRequest, func(ipscan.Host), func(int, int)) (ipscan.Report, error) {
	h := ipscan.Host{Ports: []int{443, 465, 993, 995}}
	for _, port := range h.Ports {
		h.Services = append(h.Services, ipscan.Service{Port: port, TLS: true})
	}
	return ipscan.Report{Hosts: []ipscan.Host{h}, Scanned: 1, Total: 1}, nil
}

func (b busyTools) CheckTLS(ctx context.Context, q tlscheck.Request, said func(tlscheck.Report)) (tlscheck.Report, error) {
	defer b.now.Add(-1)
	if b.now.Add(1) > b.most {
		b.over.Add(1)
		return tlscheck.Report{}, errors.New("too many at once")
	}
	time.Sleep(20 * time.Millisecond)
	return b.fakeTools.CheckTLS(ctx, q, said)
}

// A certificate that could not be looked at is not a port without one: with what else is
// asked meanwhile, a server takes two of them at once.
func TestACertificateThatIsNotReadIsSaid(t *testing.T) {
	same := func(err error) string { return err.Error() }
	ask := func(most int32) (allReport, int32) {
		tools := busyTools{fakeTools{&fakeNetwork{}, true}, most, new(atomic.Int32), new(atomic.Int32)}
		return app.AskAddress(t.Context(), tools, app.AddressTest{Host: "10.0.0.1", Names: true, Reason: same}, func(allReport) {}), tools.over.Load()
	}
	if r, over := ask(2); over > 0 || len(r.TLS) != 4 {
		t.Errorf("%d certificates, %d refused", len(r.TLS), over)
	}
	if r, _ := ask(0); r.Ended("tls") == nil || r.Ended("tls").Error != "too many at once" {
		t.Errorf("%+v", r.Ended("tls"))
	}
}

// cutTools are tools that are stopped while the time is being asked.
type cutTools struct {
	fakeTools
	stop context.CancelFunc
}

func (c cutTools) AskTime(ctx context.Context, q ntp.Request, said func(ntp.Report)) (ntp.Report, error) {
	c.stop()
	return ntp.Report{}, nil // as those that are stopped do
}

// What was stopped before it had ended says nothing: read, it would say that nothing answers.
func TestWhatIsCutShortSaysNothing(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	r := app.AskAddress(ctx, cutTools{fakeTools{&fakeNetwork{}, true}, stop}, app.AddressTest{Host: "10.0.0.1", Names: true, Reason: func(err error) string { return err.Error() }}, func(allReport) {})
	if r.Ended("time") != nil || r.Time != nil {
		t.Errorf("the time ended: %+v", r.Went)
	}
}

// A line opens its tool on what was asked: the target with its port, the types and the servers
// of the lookup, and nothing where nothing was found.
func TestALineOpensWhatWasAsked(t *testing.T) {
	s := openNetwork(t, netAll)
	p, all := &s.u.network, &s.u.network.pages.all
	s.app.book.List = append(s.app.book.List, app.Target{Address: "10.0.0.7:1161", Enabled: true})
	opens := func(part string) {
		p.view = netAll
		s.frame()
		s.push(all.lines[part])
		s.frame()
	}
	ask := func(at string) {
		all.target.SetText(at)
		s.push(&all.ask.run)
		s.settle("everything", func() bool { return !all.running() && all.ask.report != nil })
	}
	ask("10.0.0.7:1161")
	opens("snmp")
	if got := p.pages.snmp.device.Text(); got != "10.0.0.7:1161" {
		t.Errorf("the diagnostic is about %q", got)
	}
	opens("dns")
	s.wants("root, NS")
	opens("name")
	if d := &p.pages.dns; d.servers.Text() != "" || d.examine.Value || dnsTypes[d.typ.Selected] != dnscheck.AllTypes {
		t.Errorf("the lookup asks %q for %s", d.servers.Text(), dnsTypes[d.typ.Selected])
	}

	s = openNetwork(t, netAll)
	p, all = &s.u.network, &s.u.network.pages.all
	s.app.netErr = errors.New("down")
	ask("10.0.0.1")
	opens("time")
	if p.view != netTime || p.tools.time.ask.report != nil {
		t.Errorf("on %d, a report of nothing: %+v", p.view, p.tools.time.ask.report)
	}
}
