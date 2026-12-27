package native

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/ipscan"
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
	if got := s.app.netCalls(); len(got) != 1 || got[0] != "ipscan 10.0.0.0/30 22,80,443 500ms names services" {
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
	for _, want := range []string{"core", "core.example", "00:11:22:33:44:55", "CIMSYS Inc", "2 ms", "22, 443", "Core switch", "10.0.0.20", "80",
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
	want := "IP,Hostname,NamedBy,Workgroup,MAC,Maker,Ping(ms),TTL,OpenPorts,Services,Change\n" +
		"10.0.0.1,core.example,,,00:11:22:33:44:55,CIMSYS Inc,2.00,64,22 443,22: OpenSSH_9.6 | 443: Core switch,\n10.0.0.20,,,,,,,,80,,"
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

// Scanned again, a range is compared with what was found before: who came, who went, what
// moved. A scan that was stopped, or that could send no echo, is neither compared nor kept.
func TestAScanIsComparedWithTheOneBefore(t *testing.T) {
	s := openNetwork(t, netIPScan)
	p := &s.u.network.ips
	scan := func() {
		t.Helper()
		p.report = nil
		s.push(&p.scan)
		s.settle("the scan", func() bool { return p.report != nil && !p.scanning })
		s.frame()
		s.frame()
	}
	at := func(ip, mac string, ports ...int) ipscan.Host {
		return ipscan.Host{Addr: netip.MustParseAddr(ip), IP: ip, MAC: mac, Ports: ports}
	}
	scan()
	if strings.Contains(s.drawn(), "Compared with:") {
		t.Error("a first scan is compared")
	}
	scan()
	s.wants("Compared with:", "Nothing changed since")

	s.app.scanned = func([]ipscan.Host) []ipscan.Host {
		return []ipscan.Host{at("10.0.0.1", "00:11:22:33:44:66", 22, 80), at("10.0.0.7", "00:11:22:33:44:77")}
	}
	s.app.echoErr = "no"
	scan()
	if len(p.changes) != 0 || len(p.kept[p.key]) != 2 {
		t.Errorf("a scan with no echo: %v, %d kept", p.changes, len(p.kept[p.key]))
	}
	s.app.echoErr = ""
	scan()
	s.wants("All (3)", "New (1)", "Changed (1)", "No answer any more (1)", "another machine, +80, −443", "no answer any more")
	p.kinds.Selected = scanGone
	s.frame()
	s.frame()
	if len(p.rows) != 1 || p.rows[0].IP != "10.0.0.20" {
		t.Errorf("gone: %+v", p.rows)
	}

	// Against the one before that, and after a restart too.
	if n := len(p.earlier); n != 2 {
		t.Fatalf("%d earlier", n)
	}
	s.settle("the document", func() bool { return len(readScans(s.app.stateOf(scansKey))[p.key]) == 3 })
	p.kinds.Selected = scanAll
	p.table.Select("10.0.0.1")
	s.frame()
	s.frame()
	s.wants("The address had the card 00:11:22:33:44:55", "Opened", "Closed")
}

// The details of a host are what its ports say, and its certificate leads to the tool that
// looks at one.
func TestWhatAHostSaysIsBesideTheTable(t *testing.T) {
	s := openNetwork(t, netIPScan)
	p := &s.u.network.ips
	s.push(&p.scan)
	s.settle("the scan", func() bool { return p.report != nil })
	s.frame()
	p.table.Select("10.0.0.1")
	s.frame()
	s.frame()
	s.wants("What its ports say", "OpenSSH_9.6", "Core switch", "GoAhead", "Certificate of core.example, expired on 2020-01-02, signed by itself")
	s.push(p.looks[443])
	s.frame()
	if tls := &s.u.network.pages.tls; s.u.network.view != netTLS || tls.server.Text() != "10.0.0.1:443" || tls.run.gen == 0 {
		t.Errorf("leads to %d, about %q, asked %d times", s.u.network.view, tls.server.Text(), tls.run.gen)
	}
	s.u.network.view = netIPScan
	s.frame()
	s.push(&p.all)
	if all := &s.u.network.pages.all; s.u.network.view != netAll || all.target.Text() != "10.0.0.1" || !all.running() {
		t.Errorf("everything: on %d, about %q", s.u.network.view, all.target.Text())
	}
	s.u.network.view = netIPScan
	s.u.anon.on = true
	s.frame()
	if d := s.drawn(); strings.Contains(d, "core.example") {
		t.Errorf("Anonymous Mode shows:\n%s", d)
	}
}

func TestTheScansKeptAreBounded(t *testing.T) {
	k := keptScans{}
	now := time.Now()
	for i := range maxRangesKept + 3 {
		k[strconv.Itoa(i)] = []ipscan.Kept{{At: now.Add(time.Duration(i) * time.Hour)}}
	}
	raw, err := k.write()
	if err != nil {
		t.Fatal(err)
	}
	back := readScans(raw)
	if _, oldest := back["0"]; oldest || len(back) != maxRangesKept {
		t.Errorf("%d kept, the oldest among them: %v", len(back), oldest)
	}
	big := make([]ipscan.KeptHost, 65536)
	for i := range big {
		big[i] = ipscan.KeptHost{IP: "10.100.100.100", MAC: "00:11:22:33:44:55", Name: "a-machine.example"}
	}
	k = keptScans{"x": {{At: now, Hosts: big}, {At: now.Add(-time.Hour), Hosts: big}}}
	if raw, err = k.write(); err != nil || len(raw) > maxScanBytes {
		t.Errorf("%v, %d octets", err, len(raw))
	}
	for _, bad := range []string{"", "null", "[]", "{"} {
		if k := readScans(bad); k == nil || len(k) != 0 {
			t.Errorf("%q: %v", bad, k)
		}
	}
	// One that is too large by itself takes no other with it.
	k = keptScans{"x": {{At: now, Hosts: slices.Concat(big, big, big, big)}}, "y": {{At: now.Add(-time.Hour)}}}
	if raw, err = k.write(); err != nil || len(k["y"]) != 1 || len(k["x"]) != 0 {
		t.Errorf("%d and %d kept beside one that is too large, %d octets, %v", len(k["y"]), len(k["x"]), len(raw), err)
	}
}
