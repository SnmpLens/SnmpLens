package native

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/netaddr"
)

// Wake-on-LAN sends the packet where the form says, and says it was sent, not
// that the machine woke; a machine kept is written down, woken from its row
// and dropped from it, and a host the IP scanner found is kept from there.
func TestMachinesAreWokenAndKept(t *testing.T) {
	s := openNetwork(t, netWake)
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

	s.u.network.view = netIPScan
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

	s.u.network.view = netWake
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
	s := openNetwork(t, netSubnet)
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
	if s.u.network.view != netIPScan || s.u.network.ips.addresses.Text() != "10.1.16.0/20" {
		t.Errorf("handed to the scanner as %q", s.u.network.ips.addresses.Text())
	}
	s.u.network.view = netSubnet
	s.frame()
	s.push(&n.discover)
	s.frame()
	if s.u.network.view != netDiscovery || s.u.network.cidr.Text() != "10.1.16.0/20" {
		t.Errorf("handed to the discovery as %q", s.u.network.cidr.Text())
	}

	s.u.network.view = netSubnet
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
