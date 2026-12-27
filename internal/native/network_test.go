package native

import (
	"context"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/clocks"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
	"SnmpLens/pkg/vpn"
)

// fakeNetwork answers the Network tab: a scan finds two devices and misses
// one. Its tools are in toolsfrom_test.go.
type fakeNetwork struct {
	netMu    sync.Mutex
	netAsked []string
	emit     func(name string, data any)
	ports    portmap.Map
	seen     []topology.Sighting
	silent   map[string]string
	wrong    map[string]storage.SourceAlerts
	netErr   error
	// tables is how often the switches' tables were asked for.
	tables int
	// ipHold holds an IP scan and a traceroute until they are stopped; echoErr is
	// the system refusing echoes.
	// scanned is what the scan gives instead of its own.
	scanned func([]ipscan.Host) []ipscan.Host
	ipHold  chan struct{}
	echoErr string
	// traffic is what each reading of a device's ports gives.
	traffic func(device string, before *traffic.Reading) (*traffic.Reading, error)
	// counted is what each reading of the ports of links gives.
	counted func(ports map[string][]int, before map[string]*traffic.Reading) map[string]*traffic.Reading
	// routed is what a device's routing table gives.
	routed func(ctx context.Context, device string, said func(int)) (*routes.Table, error)
	// tunnelled is what a device answers of its VPNs.
	tunnelled func(ctx context.Context, device string, said func(int)) (*vpn.Table, error)
	// told is what a device says of its clock.
	told func(ctx context.Context, device string) (*clocks.Clock, error)
	// layered is what a device answers for the layers of a map.
	layered func(device string) app.LayerReading
	// ways are the routes of the devices a path goes through.
	ways map[string][]routes.Route
	// device is what a section of a device's sheet gives.
	device func(ctx context.Context, device string, section devicesheet.Section) (devicesheet.Sheet, error)
}

func (f *fakeNetwork) ReadDevice(ctx context.Context, device, answeredTo string, section devicesheet.Section) (devicesheet.Sheet, error) {
	f.note(strings.TrimSpace("device " + device + " " + strconv.Itoa(int(section)) + " " + answeredTo))
	return f.device(ctx, device, section)
}

func (f *fakeNetwork) ReadTraffic(_ context.Context, device string, before *traffic.Reading) (*traffic.Reading, error) {
	f.note("traffic " + device)
	return f.traffic(device, before)
}

func (f *fakeNetwork) ReadPorts(_ context.Context, ports map[string][]int, before map[string]*traffic.Reading) (map[string]*traffic.Reading, error) {
	var list []string
	for device, on := range ports {
		slices.Sort(on)
		list = append(list, fmt.Sprint(device, on))
	}
	slices.Sort(list)
	f.note("ports of " + strings.Join(list, " "))
	return f.counted(ports, before), nil
}

func (f *fakeNetwork) ReadRoutes(ctx context.Context, device string, said func(int)) (*routes.Table, error) {
	f.note("routes " + device)
	return f.routed(ctx, device, said)
}

func (f *fakeNetwork) ReadClock(ctx context.Context, device string) (*clocks.Clock, error) {
	f.note("clock " + device)
	return f.told(ctx, device)
}

func (f *fakeNetwork) ReadVPN(ctx context.Context, device string, said func(int)) (*vpn.Table, error) {
	f.note("vpn " + device)
	return f.tunnelled(ctx, device, said)
}

func (f *fakeNetwork) ReadLayers(_ context.Context, round app.LayerRound, said func(done, of int)) (map[string]app.LayerReading, error) {
	f.note("layers of " + strings.Join(slices.Sorted(maps.Keys(round.Ask)), ","))
	out := map[string]app.LayerReading{}
	for d, ask := range round.Ask {
		r := f.layered(d)
		// What it was not asked is not said.
		whole := r.Said
		r.Said = layers.Said{}
		for _, layer := range ask {
			switch layer {
			case layers.VPN:
				r.VPN = whole.VPN
			case layers.Links:
				r.Ports = whole.Ports
			case layers.Vlans:
				r.VLANs = whole.VLANs
			case layers.Tree:
				r.Tree = whole.Tree
			case layers.Routes:
				r.Routing = whole.Routing
			case layers.Served:
				r.Services = whole.Services
			case layers.Plugged:
				r.Machines = whole.Machines
			}
		}
		out[d] = r
		said(len(out), len(round.Ask))
	}
	return out, nil
}

func (f *fakeNetwork) NameMachines(_ context.Context, addresses []netip.Addr) map[netip.Addr]string {
	f.note(fmt.Sprintf("names of %d", len(addresses)))
	out := map[netip.Addr]string{}
	for _, a := range addresses {
		out[a] = ""
		if a.As4()[3] == 51 {
			out[a] = "printer-hall.example"
		}
	}
	return out
}

func (f *fakeNetwork) TryMachines(_ context.Context, addresses []netip.Addr, found func(ipscan.Host)) error {
	f.note(fmt.Sprintf("try %d", len(addresses)))
	for _, a := range addresses {
		if a.As4()[3] == 51 {
			found(ipscan.Host{Addr: a, Ports: []int{80, 9100}})
		}
	}
	return nil
}

func (f *fakeNetwork) OwnAddresses() []netip.Addr {
	return []netip.Addr{netip.MustParseAddr("10.0.0.77")}
}

func (f *fakeNetwork) RouteTo(_ context.Context, device string, to netip.Addr) ([]routes.Route, bool, error) {
	f.note("route " + device + " " + to.String())
	t := routes.Table{Routes: f.ways[device]}
	var found []routes.Route
	for _, i := range t.Lookup(to) {
		found = append(found, t.Routes[i])
	}
	return found, len(t.Routes) > 0, nil
}

func (f *fakeNetwork) note(s string) {
	f.netMu.Lock()
	defer f.netMu.Unlock()
	f.netAsked = append(f.netAsked, s)
}

func (f *fakeNetwork) netCalls() []string {
	f.netMu.Lock()
	defer f.netMu.Unlock()
	return slices.Clone(f.netAsked)
}

func (f *fakeNetwork) Discover(_ context.Context, cidr string, profiles []string, timeout int, progress func(snmp.Scanned)) ([]snmp.DiscoveryResult, error) {
	f.note("discover " + cidr + " " + strings.Join(profiles, ",") + " " + strings.Repeat("s", timeout))
	progress(snmp.Scanned{Current: 2, Total: 3, IP: "10.0.0.2"})
	return []snmp.DiscoveryResult{
		{IP: "10.0.0.1", SysName: "core", Vendor: "Cisco", SysObjectID: "1.3.6.1.4.1.9.1.1208", SysDescr: "=IOS", SysUpTime: "1d", ResponseTime: 12, Reachable: true},
		{IP: "10.0.0.2", ResponseTime: 2000, Error: "timeout"},
		{IP: "10.0.0.3", ResponseTime: 40, Error: "get failed: refused", AnswersV3: true},
		{IP: "10.0.0.9", SysName: "edge", ResponseTime: 30, Reachable: true, Credential: "p-edge"},
	}, f.netErr
}

func (f *fakeNetwork) MapPorts(sw string, gateways []string, resolveNames bool) (portmap.Map, error) {
	f.note("ports " + sw + " " + strings.Join(gateways, ",") + " " + map[bool]string{true: "names", false: "-"}[resolveNames])
	return f.ports, f.netErr
}

func (f *fakeNetwork) PortMapCancel() { f.note("ports cancel") }

// ReadMap answers as the devices of f.seen do, those of f.silent apart.
func (f *fakeNetwork) ReadMap(ctx context.Context, round app.MapRound, progress func(app.TopologyProgress)) (app.MapReading, error) {
	devices, links := round.Devices, round.Links
	hops := "all"
	if round.Hops != app.EveryHop {
		hops = strings.Repeat("h", round.Hops)
	}
	note := "map " + strings.Join(devices, ",") + " " + hops + map[bool]string{true: " links", false: ""}[links]
	if len(round.Except) > 0 {
		note += " but " + strings.Join(round.Except, ",")
	}
	f.note(note)
	f.netMu.Lock()
	defer f.netMu.Unlock()
	if f.netErr != nil {
		return app.MapReading{}, f.netErr
	}
	if round.Tables {
		f.tables++
	}
	r := app.MapReading{Answers: map[string]string{}, Walked: links, Tables: round.Tables, Unanswered: map[string]string{}}
	for _, d := range devices {
		r.Answers[d] = f.silent[d]
	}
	for _, s := range f.seen {
		asked := slices.Contains(devices, s.Address)
		if !links || !asked && (round.Hops == 0 || slices.Contains(round.Except, s.Address)) {
			continue
		}
		if why := f.silent[s.Address]; why == "" {
			if !round.Tables {
				s.Behind, s.Stations = nil, 0
			}
			r.Seen = append(r.Seen, s)
			progress(app.TopologyProgress{Walked: len(r.Seen)})
		} else if !asked {
			r.Unanswered[s.Address] = why
		}
	}
	return r, nil
}

func (f *fakeNetwork) DeviceAlerts(devices map[string][]string) (map[string]storage.SourceAlerts, error) {
	f.netMu.Lock()
	defer f.netMu.Unlock()
	out := map[string]storage.SourceAlerts{}
	for device, names := range devices {
		for _, name := range names {
			if a, ok := f.wrong[name]; ok {
				out[device] = a
			}
		}
	}
	return out, nil
}

func (f *fakeNetwork) AcknowledgeDevice(names []string, until string) error {
	f.note("acknowledge " + strings.Join(names, ",") + " " + until)
	f.netMu.Lock()
	defer f.netMu.Unlock()
	for _, name := range names {
		delete(f.wrong, name)
	}
	return nil
}

// answersAs changes what the devices do from now on.
func (f *fakeNetwork) answersAs(silent map[string]string, wrong map[string]storage.SourceAlerts) {
	f.netMu.Lock()
	defer f.netMu.Unlock()
	f.silent, f.wrong = silent, wrong
}

func openNetwork(t *testing.T, view int) *shell {
	t.Helper()
	s := newShell(t, 1400)
	s.app.emit = func(name string, data any) { s.u.m.onEvent(name, data) }
	s.app.book = &app.TargetBook{List: []app.Target{
		{Address: "10.0.0.1", Label: "core", Enabled: true},
		{Address: "10.0.0.5", Enabled: true},
	}, Profiles: []app.ProfileRef{{ID: "p-edge", Name: "Edge", Version: "v2c"}}}
	s.u.tab.Selected = indexOf(tabNetwork)
	s.frame()
	s.u.network.view = view
	// What the tools can do here is asked in the background, and a box for what they cannot
	// is not drawn: a test that ticks one waits, as a person has to.
	s.settle("what this computer can do", func() bool { _, known := s.u.toolsComputer(); return known })
	return s
}

// A scan asks with the identifiers chosen and the timeout, says how far it
// got and what it found, and a device found is added with the profile it
// answered to; one the list holds is said to be there.
func TestADiscoveryScansAndAddsWhatAnswered(t *testing.T) {
	s := openNetwork(t, netDiscovery)
	p := &s.u.network
	p.cidr.SetText("  ")
	s.push(&p.scan)
	if said := s.settle("no range", func() bool { return len(s.said) > 0 }); said[0] != "192.168.1.0/24, 2001:db8::/120 or ::1" {
		t.Errorf("no range: %q", said)
	}
	p.cidr.SetText("10.0.0.0/29")
	p.timeout.Selected = 2
	s.tick(p.asks[""])
	if ids, _ := p.scanProfiles(); len(ids) != 0 {
		t.Errorf("with nothing ticked, %q", ids)
	}
	s.push(&p.scan)
	if p.scanning {
		t.Error("a scan with no identifiers")
	}
	s.tick(p.asks[""])
	s.tick(p.asks["p-edge"])
	if _, n := p.scanProfiles(); n != 2 || !strings.Contains(s.drawn(), "these 2 communities, in clear") {
		t.Errorf("%d communities, and nothing says they go in clear", n)
	}
	s.said = nil
	s.push(&p.scan)
	said := s.settle("the scan", func() bool { return len(p.results) == 4 && len(s.said) > 0 })
	if got := s.app.netCalls(); len(got) != 1 || got[0] != "discover 10.0.0.0/29 ,p-edge sssss" {
		t.Errorf("asked %q", got)
	}
	if said[0] != "Scan complete: 2 device(s) found out of 4 IPs" {
		t.Errorf("said %q", said)
	}

	s.tick(&p.reachableOnly)
	// The one that refused every user is there: it is shown with them.
	if n := len(p.shownResults()); n != 3 || !strings.Contains(s.drawn(), "none of these users may read it") {
		t.Errorf("%d rows shown with the reachable alone", n)
	}
	s.said = nil
	s.push(p.add["10.0.0.9"])
	s.settle("added", func() bool { return len(s.said) > 0 })
	if i := slices.IndexFunc(s.app.book.List, func(t app.Target) bool { return t.Address == "10.0.0.9" }); i < 0 || s.app.book.Profile("10.0.0.9") != "p-edge" {
		t.Errorf("the device was added as %v with %q", s.app.book.List, s.app.book.Profile("10.0.0.9"))
	}
	s.said = nil
	s.push(p.add["10.0.0.1"])
	s.settle("the other", func() bool { return len(s.said) > 0 })
	if s.app.book.Profile("10.0.0.1") != "" {
		t.Error("a device that answered to the defaults was given a profile")
	}
	s.said = nil
	s.push(&p.addAll)
	if said := s.settle("all added", func() bool { return len(s.said) > 0 }); said[0] != "All reachable devices are already in targets" {
		t.Errorf("adding all again: %q", said)
	}

	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "scan.csv")}
	s.u.files = fd
	s.push(&p.csv)
	s.settle("the CSV", func() bool { return slices.Contains(s.said, "Saved to "+fd.path) })
	csv, _ := os.ReadFile(fd.path)
	want := "IP,SysName,Vendor,SysObjectID,SysDescr,SysUpTime,ResponseTime(ms),Reachable,Identifiers\n" +
		"10.0.0.1,core,Cisco,1.3.6.1.4.1.9.1.1208,'=IOS,1d,12,true,Default identifiers\n10.0.0.3,,,,,,40,false,\n10.0.0.9,edge,,,,,30,true,Edge"
	if string(csv) != want || !strings.HasPrefix(fd.asked[0].DefaultFilename, "discovery-") {
		t.Errorf("exported %q as %q", csv, fd.asked[0].DefaultFilename)
	}
}
