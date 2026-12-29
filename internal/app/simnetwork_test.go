package app

import (
	"context"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/topology"
)

// A network is made, started, made targets and mapped from its first device
// alone, then deleted with everything it brought and nothing else.
func TestANetworkIsMadeMappedAndDeleted(t *testing.T) {
	simtest.OwnAddress(t, 40) // elsewhere the devices share an address, and no neighbour can be followed
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	ctx := context.Background()
	if err := life.ChangeTargets(func(b *TargetBook) error { b.Remove("127.0.0.1"); return b.Add("192.0.2.9", "mine", "", "") }); err != nil {
		t.Fatal(err)
	}
	alone, err := l.SimulatorSaveDevice(simDevice())
	if err != nil {
		t.Fatal(err)
	}

	var last SimulatedNetworkProgress
	spec := SimulatedNetworkSpec{Name: "Campus", Devices: 40, Sites: 2, Quiet: true, Traps: true, Targets: true}
	made, err := life.CreateSimulatedNetwork(ctx, spec, func(p SimulatedNetworkProgress) { last = p })
	if err != nil {
		t.Fatal(err)
	}
	if made.Devices != 40 || made.Started != 40 || made.Sites != 2 || made.Failed != "" || made.NoTargets != "" || last != (SimulatedNetworkProgress{40, 40}) {
		t.Fatalf("made %+v, last said %+v", made, last)
	}
	if _, err := life.CreateSimulatedNetwork(ctx, spec, nil); err == nil {
		t.Error("a second network of one name")
	}

	book := life.Targets()
	group := ""
	for _, g := range book.Groups {
		if g.Name == "Campus" {
			group = g.ID
		}
	}
	var seeds []string
	profiles := map[string]bool{}
	for _, tg := range book.List {
		if tg.Address != "192.0.2.9" {
			seeds = append(seeds, tg.Address)
			profiles[book.Profile(tg.Address)] = true
			if book.GroupOf(tg.Address) != group || group == "" || tg.Label == "" {
				t.Errorf("%+v is in the group %q", tg, book.GroupOf(tg.Address))
			}
		}
	}
	if got := slices.Sorted(slices.Values(made.Targets)); !slices.Equal(got, slices.Sorted(slices.Values(seeds))) {
		t.Errorf("the targets returned are %q", got)
	}
	if len(seeds) != 40 || len(profiles) != 1 || profiles[""] {
		t.Fatalf("%d targets with the profiles %v", len(seeds), profiles)
	}

	// The whole of it from one device: a neighbour is given by its address, and
	// the target there is written with a port.
	r, err := life.ReadMap(ctx, MapRound{Devices: seeds[:1], Links: true, Hops: EveryHop}, nil)
	if err != nil {
		t.Fatal(err)
	}
	quiet := 0
	for _, d := range l.ListSimulatedDevices() {
		if d.Quiet {
			quiet++
		}
	}
	if len(r.Seen) != 40-quiet || quiet == 0 {
		t.Errorf("%d devices found, of 40 with %d quiet: %v", len(r.Seen), quiet, r.Unanswered)
	}
	// All of them, with the tables: one tree, the quiet ones on their port.
	if r, err = life.ReadMap(ctx, MapRound{Devices: seeds, Links: true, Tables: true}, nil); err != nil {
		t.Fatal(err)
	}
	g, _ := topology.Draw(r.Seen)
	joined := map[string]bool{}
	for _, k := range g.Links {
		joined[k.A], joined[k.B] = true, true
	}
	for _, n := range g.Nodes {
		if !n.Managed || !joined[n.ID] {
			t.Errorf("%s: managed %v, joined %v", n.Name, n.Managed, joined[n.ID])
		}
	}

	// From a device of one site to one of the other, by the routes each device on
	// the way is asked for: its core, and the router between the two at least.
	owners, at := routes.Owners{}, map[string]string{}
	for _, s := range r.Seen {
		at[s.Name] = s.Address
		for _, a := range s.Addresses {
			owners.Know(s.Address, netip.MustParseAddr(a))
		}
	}
	ends := map[int]string{}
	for _, d := range l.ListSimulatedDevices() {
		switch d.Model {
		case "cisco-catalyst-9300", "cisco-isr-4331", "fortigate-60f":
		default:
			if d.Site > 0 {
				ends[d.Site] = at[d.Name]
			}
		}
	}
	if len(ends) != 2 {
		t.Fatalf("a device of each site: %v", ends)
	}
	sites := slices.Sorted(maps.Keys(ends))
	goal := slices.IndexFunc(r.Seen, func(s topology.Sighting) bool { return s.Address == ends[sites[0]] })
	p := routes.Follow(ctx, ends[sites[1]], netip.MustParseAddr(r.Seen[goal].Addresses[0]), life.RouteTo,
		func(_ string, a netip.Addr) []string { return owners.Of(a) }, nil, func(routes.Path) {})
	if last := p.Ends(); len(last) != 1 || last[0].Ways[0].End != routes.Arrives || last[0].Ways[0].Next != ends[sites[0]] || len(p.Hops) < 3 {
		t.Errorf("from one site to the other: %+v", p)
	}

	// Stopped, its targets are set aside: an operation does not wait for forty
	// devices that will not answer. The others stay as they are.
	active := func() int {
		n := 0
		for _, tg := range life.Targets().List {
			if tg.Enabled {
				n++
			}
		}
		return n
	}
	if err := life.StopSimulatedNetwork("Campus"); err != nil {
		t.Fatal(err)
	}
	if n := active(); n != 1 {
		t.Errorf("%d targets are active once it is stopped", n)
	}
	for _, d := range l.ListSimulatedDevices() {
		if d.Running {
			t.Fatalf("%s still runs", d.Name)
		}
	}
	if err := life.StartSimulatedNetwork(ctx, "Campus", nil); err != nil {
		t.Fatal(err)
	}
	if n := active(); n != 41 {
		t.Errorf("%d targets are active once it is started again", n)
	}
	if again, err := life.TargetSimulatedNetwork("Campus"); err != nil || len(again) != 40 || len(life.Targets().List) != 41 {
		t.Errorf("made targets twice: %d of them, %d in the list, %v", len(again), len(life.Targets().List), err)
	}
	if err := life.DeleteSimulatedNetwork("Campus"); err != nil {
		t.Fatal(err)
	}
	if left := l.ListSimulatedDevices(); len(left) != 1 || left[0].ID != alone.ID || len(l.ListSimulatorLinks()) != 0 {
		t.Errorf("left: %d devices, %d cables", len(left), len(l.ListSimulatorLinks()))
	}
	if sec, err := l.SimulatorDeviceCredentials(alone.ID); err != nil || sec.Community != simDevice().Community {
		t.Errorf("the other device's credentials: %+v, %v", sec, err)
	}
	book = life.Targets()
	ids, err := l.snmpIdentifiers()
	if err != nil {
		t.Fatal(err)
	}
	if len(book.List) != 1 || slices.ContainsFunc(book.Groups, func(g TargetGroup) bool { return g.Name == "Campus" }) || len(ids.Profiles) != 0 {
		t.Errorf("left: %+v, the groups %+v, %d profiles", book.List, book.Groups, len(ids.Profiles))
	}
}

// Given up, a network is kept with what was started; its devices start with the
// application when they are asked to, all at once.
func TestANetworkGivenUpIsKept(t *testing.T) {
	a, _ := simApp(t)
	a.dataDir = t.TempDir()
	ctx, stop := context.WithCancel(context.Background())
	stop()
	made, err := a.createSimulatedNetwork(ctx, SimulatedNetworkSpec{Name: "Lab", Devices: 12, Sites: 1, AutoStart: true}, nil)
	if err != nil || made.Started != 0 || len(a.sim.devices) != 12 {
		t.Fatalf("%+v, %d kept: %v", made, len(a.sim.devices), err)
	}
	a.startAutoSimulated()
	for _, d := range a.sim.devices {
		if _, running := a.sim.fleet.Status(d.ID); !running {
			t.Errorf("%s does not run", d.Name)
		}
		if d.Community != "" {
			t.Errorf("%s has its community in the file", d.Name)
		}
	}
}

// One box has a whole network live by itself, running or not, and something breaks down in
// it as often as asked, whichever device it is.
func TestANetworkLivesByItself(t *testing.T) {
	a, _ := simApp(t)
	a.dataDir = t.TempDir()
	life := &Lifecycle{a: a}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := a.createSimulatedNetwork(ctx, SimulatedNetworkSpec{Name: "Lab", Devices: 12, Sites: 1, Live: true, Outages: true}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.createSimulatedNetwork(ctx, SimulatedNetworkSpec{Name: "Other", Devices: 12, Sites: 1}, nil); err != nil {
		t.Fatal(err)
	}
	is := func(when string, on bool, mishaps string) {
		t.Helper()
		for _, d := range a.ListSimulatedDevices() {
			on, mishaps := on, mishaps
			if d.Network != "Lab" {
				on, mishaps = false, ""
			}
			if d.Pilot != on || d.Mishaps != mishaps {
				t.Errorf("%s, %s of %s: %v, a breakdown every %q", when, d.Name, d.Network, d.Pilot, d.Mishaps)
			}
		}
	}
	is("made", true, "12h0m0s")
	var held simulator.PageControl
	first := a.sim.ofNetworkLocked("Lab")[0]
	page, err := life.SimulatedPage(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range page.Controls {
		if c.Level != nil && c.Shape != nil && held.Key == "" {
			held = c
		}
	}
	if held.Key == "" {
		t.Fatalf("%s has nothing with a shape", first.Model)
	}
	if err := life.PilotSimulatedNetwork("Lab", false, 0); err != nil {
		t.Fatal(err)
	}
	is("stopped", false, "")

	// A value held by hand on one that does not run is left to its shape, as on one that does.
	if err := life.SetSimulatedControl(first.ID, held.Key, held.Level.Max, true); err != nil {
		t.Fatal(err)
	}
	if err := life.StartSimulatedNetwork(context.Background(), "Lab", nil); err != nil {
		t.Fatal(err)
	}
	if err := life.PilotSimulatedNetwork("Lab", true, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	is("running", true, "2h0m0s")
	if set := a.sim.ofNetworkLocked("Lab")[0].Controls; len(set) != 0 {
		t.Errorf("%s keeps %v by hand", first.Name, set)
	}

	// Read again, it is as it was left.
	b := &App{secrets: a.secrets, sim: newSimulatorService(filepath.Dir(a.sim.path))}
	a = b
	is("read again", true, "2h0m0s")
}

// Networks do not meet: neither their addresses here nor their subnets.
func TestNetworksKeepApart(t *testing.T) {
	a, _ := simApp(t)
	a.dataDir = t.TempDir()
	ctx, stop := context.WithCancel(context.Background())
	stop()
	for i := range 3 {
		if _, err := a.createSimulatedNetwork(ctx, SimulatedNetworkSpec{Name: fmt.Sprint("n", i), Devices: 25, Sites: 3}, nil); err != nil {
			t.Fatal(err)
		}
	}
	listen, names, sites := map[string]bool{}, map[string]bool{}, map[int]string{}
	for _, d := range a.sim.devices {
		if listen[d.Listen()] || names[d.Name] {
			t.Errorf("%s at %s is there twice", d.Name, d.Listen())
		}
		listen[d.Listen()], names[d.Name] = true, true
		if of := sites[d.Site]; of != "" && of != d.Network {
			t.Errorf("site %d is in %s and %s", d.Site, of, d.Network)
		}
		sites[d.Site] = d.Network
	}
}

func TestWhereANetworkAnswers(t *testing.T) {
	devices := []simulator.Device{{Site: 3}, {Site: 3}, {Site: 4}}
	all := func(string) bool { return true }
	own := func(listen string) bool {
		return strings.HasPrefix(listen, "127.0.0.1:") && listen != "127.0.0.1:20001"
	}
	for _, tc := range []struct {
		name, goos string
		taken      []string
		free       func(string) bool
		want       string
	}{
		{"Linux", "linux", nil, all, "[{127.20.3.1 1161} {127.20.3.2 1161} {127.20.4.1 1161}]"},
		{"a second one", "linux", []string{"127.20.1.1:1161"}, all, "[{127.21.3.1 1161} {127.21.3.2 1161} {127.21.4.1 1161}]"},
		{"Windows", "windows", nil, all, "[{127.20.3.1 161} {127.20.3.2 161} {127.20.4.1 161}]"},
		{"macOS", "darwin", []string{"127.0.0.1:20002"}, own, "[{127.0.0.1 20000} {127.0.0.1 20003} {127.0.0.1 20004}]"},
	} {
		if got := fmt.Sprint(networkAddresses(tc.goos, 20, devices, tc.taken, tc.free)); got != tc.want {
			t.Errorf("%s: %s", tc.name, got)
		}
	}
}

// The editor knows nothing of a generated network, and saving a device of one
// does not take it out of it.
func TestADeviceSavedStaysInItsNetwork(t *testing.T) {
	a, _ := simApp(t)
	a.dataDir = t.TempDir()
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := a.createSimulatedNetwork(ctx, SimulatedNetworkSpec{Name: "Lab", Devices: 10, Sites: 1, Outages: true, Quiet: true}, nil); err != nil {
		t.Fatal(err)
	}
	was := a.sim.devices[4]
	d := simulator.Device{ID: was.ID, Name: "renamed", Model: was.Model, Address: was.Address, Port: was.Port, Versions: was.Versions, Community: "public"}
	saved, err := a.SimulatorSaveDevice(d)
	if err != nil {
		t.Fatal(err)
	}
	now := a.sim.devices[4]
	if saved.Network != "Lab" || now.Name != "renamed" || now.Site != was.Site || now.Quiet != was.Quiet || now.Faults != was.Faults {
		t.Errorf("saved as %+v", now)
	}
	copied, err := a.SimulatorDuplicateDevice(was.ID, "copy")
	if err != nil || copied.Network != "" {
		t.Errorf("a copy is of the network: %+v, %v", copied, err)
	}
}

// A network brought back from its file beside itself is another one: another
// name, other sites, other addresses, cabled as it was.
func TestANetworkImportedBesideItself(t *testing.T) {
	a, _ := simApp(t)
	a.dataDir = t.TempDir()
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := a.createSimulatedNetwork(ctx, SimulatedNetworkSpec{Name: "Lab", Devices: 25, Sites: 2}, nil); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, d := range a.sim.devices {
		ids = append(ids, d.ID)
	}
	raw, _, err := a.exportDevices(ids, true)
	if err != nil {
		t.Fatal(err)
	}
	cables := len(a.sim.links)
	for _, r := range a.importDevices("lab.json", raw) {
		if !r.Success {
			t.Errorf("%s: %s", r.Name, r.Error)
		}
	}
	of := map[string]map[int]int{}
	listen := map[string]bool{}
	for _, d := range a.sim.devices {
		if of[d.Network] == nil {
			of[d.Network] = map[int]int{}
		}
		of[d.Network][d.Site]++
		listen[d.Listen()] = true
	}
	if len(of) != 2 || len(of["Lab"]) != 2 || len(of["Lab 2"]) != 2 || len(listen) != 50 || len(a.sim.links) != 2*cables {
		t.Fatalf("networks %v, %d addresses, %d cables for %d", of, len(listen), len(a.sim.links), cables)
	}
	for site := range of["Lab"] {
		if of["Lab 2"][site] != 0 {
			t.Errorf("both are at the site %d", site)
		}
	}
}

// Measured by hand: SIMNET=500 go test -run TestALargeNetwork -v.
func TestALargeNetworkStarts(t *testing.T) {
	if os.Getenv("SIMNET") == "" {
		t.Skip("SIMNET is not set")
	}
	n := 0
	fmt.Sscan(os.Getenv("SIMNET"), &n)
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	made, err := life.CreateSimulatedNetwork(context.Background(), SimulatedNetworkSpec{Name: "Big", Devices: n, Sites: 5, Targets: true}, nil)
	t.Logf("%+v %v", made, err)
}
