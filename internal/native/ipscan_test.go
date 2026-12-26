package native

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
)

// The IP scanner offers this machine's network, scans what the form says,
// lists what answered in address order with its name, MAC, round trip and
// open ports, adds a host to the targets with the default identifiers, and
// writes the CSV.
func TestTheIPScannerListsWhatAnswered(t *testing.T) {
	s := openNetwork(t, netIPScan)
	p := &s.u.network.ips
	s.settle("this computer's network", func() bool { return p.addresses.Text() == "10.0.0.0/24" })
	if got := p.ports.Text(); got != defaultScanPorts {
		t.Errorf("ports offered: %q", got)
	}
	p.addresses.SetText(" ")
	s.push(&p.scan)
	if said := s.settle("no range", func() bool { return len(s.said) > 0 }); said[0] != "Enter the addresses to scan" {
		t.Errorf("no range: %q", said)
	}
	p.addresses.SetText("10.0.0.0/30")
	p.ports.SetText("22,80,443")
	p.timeout.Selected = 1
	s.said = nil
	s.push(&p.scan)
	said := s.settle("the scan", func() bool { return p.report != nil && len(s.said) > 0 })
	if got := s.app.netCalls(); len(got) != 1 || got[0] != "ipscan 10.0.0.0/30 22,80,443 500ms names" {
		t.Errorf("asked %q", got)
	}
	if said[0] != "Scan complete: 2 host(s) answered out of 3 addresses" {
		t.Errorf("said %q", said)
	}
	if len(p.hosts) != 2 || p.hosts[0].IP != "10.0.0.1" || p.hosts[0].MAC != "00:11:22:33:44:55" {
		t.Fatalf("listed %+v", p.hosts)
	}
	s.frame()
	drawn := s.drawn()
	for _, want := range []string{"core", "core.example", "00:11:22:33:44:55", "2 ms", "64", "22, 443", "10.0.0.20", "80",
		"2 host(s) answered out of 3 addresses"} {
		if !strings.Contains(drawn, want) {
			t.Errorf("%q is not drawn:\n%s", want, drawn)
		}
	}

	s.said = nil
	s.push(p.add["10.0.0.20"])
	s.settle("added", func() bool { return len(s.said) > 0 })
	if i := slices.IndexFunc(s.app.book.List, func(t app.Target) bool { return t.Address == "10.0.0.20" }); i < 0 || s.app.book.Profile("10.0.0.20") != "" {
		t.Errorf("the host was added as %v with %q", s.app.book.List, s.app.book.Profile("10.0.0.20"))
	}
	s.said = nil
	s.push(&p.addAll)
	if said := s.settle("all added", func() bool { return len(s.said) > 0 }); said[0] != "Every host found is already in targets" {
		t.Errorf("adding all again: %q", said)
	}

	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "scan.csv")}
	s.u.files = fd
	s.push(&p.csv)
	s.settle("the CSV", func() bool { return slices.Contains(s.said, "Saved to "+fd.path) })
	csv, _ := os.ReadFile(fd.path)
	want := "IP,Hostname,MAC,Ping(ms),TTL,OpenPorts\n10.0.0.1,core.example,00:11:22:33:44:55,2.00,64,22 443\n10.0.0.20,,,,,80"
	if string(csv) != want || !strings.HasPrefix(fd.asked[0].DefaultFilename, "ip-scan-") {
		t.Errorf("exported %q as %q", csv, fd.asked[0].DefaultFilename)
	}

	// Anonymous Mode masks the address, the name and the MAC as drawn. The
	// toasts said above are gone first: they quote the address as said.
	s.u.anon.on = true
	s.u.toasts = kit.Toasts{}
	s.frame()
	drawn = s.drawn()
	if strings.Contains(drawn, "core.example") || strings.Contains(drawn, "10.0.0.20") || strings.Contains(drawn, "44:55") {
		t.Errorf("Anonymous Mode shows:\n%s", drawn)
	}
}

// A scan is stopped from its button and says what it found until then; a
// system refusing echoes is said; a scan that fails says why.
func TestAnIPScanIsStoppedAndItsTroublesSaid(t *testing.T) {
	s := openNetwork(t, netIPScan)
	p := &s.u.network.ips
	s.app.ipHold = make(chan struct{})
	s.push(&p.scan)
	s.settle("scanning", func() bool { return p.scanning && len(s.app.netCalls()) == 1 })
	s.push(&p.stop)
	said := s.settle("stopped", func() bool { return !p.scanning && len(s.said) > 0 })
	if said[0] != "Scan stopped: 0 host(s) answered out of 3 addresses scanned" {
		t.Errorf("stopped: %q", said)
	}

	s.app.ipHold, s.app.echoErr = nil, "socket: operation not permitted"
	s.said = nil
	s.push(&p.scan)
	said = s.settle("no echo", func() bool { return len(s.said) > 1 })
	if !slices.Contains(said, "Echo requests could not be sent (socket: operation not permitted): the hosts were found by their TCP ports alone.") {
		t.Errorf("no echo: %q", said)
	}

	s.app.echoErr, s.app.netErr = "", errors.New("10.0.0.0/8 covers more than 65536 addresses: scan a prefix of /16 or longer")
	s.said = nil
	s.push(&p.scan)
	said = s.settle("failed", func() bool { return len(s.said) > 0 && !p.scanning })
	if said[0] != "Scan failed: 10.0.0.0/8 covers more than 65536 addresses: scan a prefix of /16 or longer" {
		t.Errorf("failed: %q", said)
	}
}
