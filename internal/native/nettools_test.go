package native

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/netaddr"
)

func openTool(t *testing.T, tool int) *shell {
	t.Helper()
	s := openNetwork(t, netTools)
	s.u.network.tools.view.Selected = tool
	s.frame()
	return s
}

// A lookup asks what the form says, shows the records with their TTL and who
// answered, a name that does not exist as an answer, and a failure as one.
func TestADNSLookupShowsWhatTheServerAnswered(t *testing.T) {
	s := openTool(t, toolDNS)
	d := &s.u.network.tools.dns
	d.name.SetText(" www.example ")
	d.typ.Selected = 1
	d.server.SetText("192.0.2.53")
	s.frame()
	s.push(&d.run)
	s.settle("the answer", func() bool { return d.answer != nil })
	s.frame()
	drawn := s.drawn()
	for _, want := range []string{"NOERROR", "www.example. AAAA", "192.0.2.53, 12.00 ms", "CNAME", "1h", "web.example.", "1m35s", "192.0.2.7"} {
		if !strings.Contains(drawn, want) {
			t.Errorf("%q is not drawn:\n%s", want, drawn)
		}
	}

	d.name.SetText("nobody.example")
	d.typ.Selected = 0
	d.server.SetText("")
	s.push(&d.run)
	s.settle("the name's absence", func() bool { return d.answer != nil && d.answer.Code == "NXDOMAIN" })
	s.frame()
	if drawn := s.drawn(); !strings.Contains(drawn, "This name does not exist") || !strings.Contains(drawn, "Authoritative") || !strings.Contains(drawn, "ns1.example.") {
		t.Errorf("a name that does not exist:\n%s", drawn)
	}

	// Stopped, a lookup says nothing; another's answer is not its own.
	d.name.SetText("silent.example")
	s.push(&d.run)
	s.settle("asking", func() bool { return slices.Contains(s.app.netCalls(), "dns silent.example A ") })
	s.frame()
	if drawn := s.drawn(); !strings.Contains(drawn, "Asking the DNS server") {
		t.Errorf("while it asks:\n%s", drawn)
	}
	s.push(&d.stop)
	s.settle("stopped", func() bool { return d.cancel == nil })
	if d.failed != "" || d.answer != nil {
		t.Errorf("stopped: %q %+v", d.failed, d.answer)
	}

	s.app.netErr = errors.New("192.0.2.53:53: i/o timeout")
	d.name.SetText("www.example")
	s.push(&d.run)
	s.settle("the failure", func() bool { return d.failed != "" })
	s.frame()
	if drawn := s.drawn(); !strings.Contains(drawn, "The lookup failed: 192.0.2.53:53: i/o timeout") {
		t.Errorf("a failure:\n%s", drawn)
	}
	if got := s.app.netCalls(); got[0] != "dns www.example AAAA 192.0.2.53" {
		t.Errorf("asked %q", got)
	}
}

func TestADNSAnswerIsMaskedInAnonymousMode(t *testing.T) {
	s := openTool(t, toolDNS)
	d := &s.u.network.tools.dns
	d.name.SetText("intranet.corp")
	s.push(&d.run)
	s.settle("the answer", func() bool { return d.answer != nil })
	s.u.setAnonymous(true)
	d.name.SetText("")
	s.frame()
	drawn := s.drawn()
	for _, leaked := range []string{"intranet.corp", "web.example", "192.0.2."} {
		if strings.Contains(drawn, leaked) {
			t.Errorf("%q is drawn:\n%s", leaked, drawn)
		}
	}
	if !strings.Contains(drawn, "NOERROR") || !strings.Contains(drawn, "CNAME") {
		t.Errorf("what is no one's is masked too:\n%s", drawn)
	}
}

// Wake-on-LAN sends the packet where the form says, and says it was sent, not
// that the machine woke; a machine kept is written down, woken from its row
// and dropped from it, and a host the IP scanner found is kept from there.
func TestMachinesAreWokenAndKept(t *testing.T) {
	s := openTool(t, toolWake)
	w := &s.u.network.tools.wake
	kept := func() (list []wakeMachine) {
		if err := json.Unmarshal([]byte(s.app.state[wakeKey]), &list); err != nil {
			t.Fatalf("%q: %v", s.app.state[wakeKey], err)
		}
		return list
	}
	w.mac.SetText("00-11-22-33-44-55")
	w.name.SetText("backup server")
	s.frame()
	s.said = nil
	s.push(&w.send)
	if said := s.settle("sent", func() bool { return len(s.said) > 0 }); said[0] != "Wake-up packet for backup server sent to 192.168.1.255, 10.0.0.255. Nothing answers one: check with a ping." {
		t.Errorf("said %q", said)
	}
	s.push(&w.keep)
	s.frame()
	if got := kept(); len(got) != 1 || got[0] != (wakeMachine{Name: "backup server", MAC: "00:11:22:33:44:55"}) {
		t.Errorf("kept %+v", got)
	}
	// The same card is the same machine.
	w.to.SetText("10.9.0.255")
	s.frame()
	s.push(&w.keep)
	s.frame()
	if got := kept(); len(got) != 1 || got[0].To != "10.9.0.255" {
		t.Errorf("kept again: %+v", got)
	}
	s.push(w.wakes["00:11:22:33:44:55"])
	s.settle("woken from its row", func() bool { return slices.Contains(s.app.netCalls(), "wake 00:11:22:33:44:55 10.9.0.255") })

	// A MAC that is none sends nothing.
	asked := len(s.app.netCalls())
	w.mac.SetText("switch-01")
	s.frame()
	s.push(&w.send)
	s.push(&w.keep)
	s.frame()
	if len(s.app.netCalls()) != asked || len(kept()) != 1 {
		t.Errorf("a MAC that is none: %q, %+v", s.app.netCalls(), kept())
	}

	s.u.network.view.Selected = netIPScan
	s.frame()
	p := &s.u.network.ips
	s.push(&p.scan)
	s.settle("the scan", func() bool { return p.report != nil })
	s.frame()
	s.push(p.wake["10.0.0.1"])
	s.frame()
	if got := kept(); len(got) != 1 || got[0].Name != "core.example" {
		t.Errorf("kept from the scanner: %+v", got)
	}

	s.u.network.view.Selected = netTools
	s.frame()
	s.push(w.drops["00:11:22:33:44:55"])
	s.frame()
	if got := s.app.state[wakeKey]; got != "[]" {
		t.Errorf("dropped, the document is %q", got)
	}
}

func TestTheMachinesKeptAreReadBack(t *testing.T) {
	got := readWakeMachines(`[{"name":"nas","mac":"00:11:22:33:44:55"},{"name":"nobody","mac":"x"},{"mac":"0011.2233.4456","address":"10.0.0.255"}]`)
	if len(got) != 2 || got[0].Name != "nas" || got[1].To != "10.0.0.255" {
		t.Errorf("read %+v", got)
	}
	for _, raw := range []string{"", "{", `{"mac":"00:11:22:33:44:55"}`} {
		if got := readWakeMachines(raw); got != nil {
			t.Errorf("%q: %+v", raw, got)
		}
	}
}

// The calculator works out what is typed as it is typed, divides it, copies
// it and hands it to the discovery and the scanner.
func TestTheSubnetCalculator(t *testing.T) {
	s := openTool(t, toolSubnet)
	n := &s.u.network.tools.subnet
	n.in.SetText("10.1.18.3 255.255.240.0")
	s.frame()
	s.frame()
	drawn := s.drawn()
	for _, want := range []string{"10.1.16.0/20", "10.1.16.1", "10.1.31.254", "10.1.31.255", "4,094", "255.255.240.0", "0.0.15.255", "Private"} {
		if !strings.Contains(drawn, want) {
			t.Errorf("%q is not drawn:\n%s", want, drawn)
		}
	}
	n.split.Selected = 4 // /24
	s.frame()
	s.frame()
	if drawn := s.drawn(); len(n.parts) != 16 || !strings.Contains(drawn, "16 networks") || !strings.Contains(drawn, "10.1.17.0/24") {
		t.Errorf("divided into %d:\n%s", len(n.parts), drawn)
	}
	n.split.Selected = 12 // /32: more than are listed
	s.frame()
	s.frame()
	if drawn := s.drawn(); len(n.parts) != maxSubnetParts || !strings.Contains(drawn, "4,096 networks, the first 1024 listed") {
		t.Errorf("divided into %d:\n%s", len(n.parts), drawn)
	}
	s.push(&n.scan)
	s.frame()
	if s.u.network.view.Selected != netIPScan || s.u.network.ips.addresses.Text() != "10.1.16.0/20" {
		t.Errorf("handed to the scanner as %q", s.u.network.ips.addresses.Text())
	}
	s.u.network.view.Selected = netTools
	s.frame()
	s.push(&n.discover)
	s.frame()
	if s.u.network.view.Selected != netDiscovery || s.u.network.cidr.Text() != "10.1.16.0/20" {
		t.Errorf("handed to the discovery as %q", s.u.network.cidr.Text())
	}

	s.u.network.view.Selected = netTools
	for in, want := range map[string]string{"10.1.2.3": "Add the size of the network", "10.1.2.3/40": "This is not a network"} {
		n.in.SetText(in)
		s.frame()
		s.frame()
		if drawn := s.drawn(); n.net != nil || !strings.Contains(drawn, want) {
			t.Errorf("%q:\n%s", in, drawn)
		}
	}
	n.in.SetText("2001:db8::/48")
	n.split.Selected = 0
	s.frame()
	n.split.Selected = 16 // /64
	s.frame()
	s.frame()
	if drawn := s.drawn(); !strings.Contains(drawn, "65,536 networks") || strings.Contains(drawn, "Broadcast") {
		t.Errorf("an IPv6 network:\n%s", drawn)
	}
}

func TestEveryScopeIsNamed(t *testing.T) {
	s := newShell(t, 1400)
	for _, scope := range netaddr.Scopes() {
		if s.u.scopeText(scope) == "" {
			t.Errorf("%s has no name", scope)
		}
	}
	if s.u.scopeText("") != "" {
		t.Error("a network of several kinds is given one")
	}
	for v, want := range map[uint32]string{0: "0s", 59: "59s", 3600: "1h", 5400: "1h30m", 172800: "2d", 90061: "1d1h1m1s"} {
		if got := ttlText(v); got != want {
			t.Errorf("%d s: %s", v, got)
		}
	}
}
