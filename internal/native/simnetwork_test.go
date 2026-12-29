package native

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
)

// aSimulatedNetwork is a network as the application would make it, not started.
func aSimulatedNetwork(t *testing.T, name string, devices, sites int) []app.SimulatedDevice {
	t.Helper()
	made, err := simulator.GenerateNetwork(simulator.NetworkSpec{Name: name, Devices: devices, Sites: sites, Quiet: true, Free: []int{1, 2, 3, 4, 5}})
	if err != nil {
		t.Fatal(err)
	}
	var out []app.SimulatedDevice
	for i, d := range made.Devices {
		out = append(out, app.SimulatedDevice{ID: fmt.Sprintf("%s-%d", name, i), Name: d.Name, Model: d.Model, Location: d.Location, Network: name, Site: d.Site,
			Quiet: d.Quiet, Address: fmt.Sprintf("127.20.%d.%d", d.Site, i%250+1), Port: 1161, Versions: []string{"v2c"}})
	}
	return out
}

func (f *fakeSimulator) CreateSimulatedNetwork(ctx context.Context, spec app.SimulatedNetworkSpec, progress func(app.SimulatedNetworkProgress)) (app.SimulatedNetworkMade, error) {
	f.noteSim(fmt.Sprintf("network %s %d on %d live %v quiet %v outages %v vpn %v traps %v targets %v auto %v",
		spec.Name, spec.Devices, spec.Sites, spec.Live, spec.Quiet, spec.Outages, spec.VPN, spec.Traps, spec.Targets, spec.AutoStart))
	progress(app.SimulatedNetworkProgress{Done: 3, Total: spec.Devices})
	if f.simHold != nil {
		select {
		case <-f.simHold:
		case <-ctx.Done():
		}
	}
	f.simMu.Lock()
	defer f.simMu.Unlock()
	for _, d := range f.simNetwork {
		d.Running, d.Pilot = ctx.Err() == nil, spec.Live
		f.simDevices = append(f.simDevices, d)
	}
	made := app.SimulatedNetworkMade{Name: spec.Name, Devices: spec.Devices, Sites: spec.Sites, Started: spec.Devices}
	if ctx.Err() != nil {
		made.Started = 3
	}
	return made, nil
}

func (f *fakeSimulator) setNetwork(name string, on bool) {
	f.simMu.Lock()
	defer f.simMu.Unlock()
	for i := range f.simDevices {
		if f.simDevices[i].Network == name {
			f.simDevices[i].Running = on
		}
	}
}

func (f *fakeSimulator) StartSimulatedNetwork(_ context.Context, name string, _ func(app.SimulatedNetworkProgress)) error {
	f.noteSim("start network " + name)
	f.setNetwork(name, true)
	return nil
}

func (f *fakeSimulator) StopSimulatedNetwork(name string) error {
	f.noteSim("stop network " + name)
	f.setNetwork(name, false)
	return nil
}

func (f *fakeSimulator) PilotSimulatedNetwork(name string, on bool, every time.Duration) error {
	f.noteSim(fmt.Sprintf("pilot network %s %v %v", name, on, every))
	f.simMu.Lock()
	defer f.simMu.Unlock()
	for i := range f.simDevices {
		if d := &f.simDevices[i]; d.Network == name {
			d.Pilot, d.Mishaps = on, ""
			if every > 0 {
				d.Mishaps = (every * time.Duration(len(f.simDevices)-1)).String()
			}
		}
	}
	return nil
}

func (f *fakeSimulator) DeleteSimulatedNetwork(name string) error {
	f.noteSim("delete network " + name)
	f.simMu.Lock()
	defer f.simMu.Unlock()
	f.simDevices = slices.DeleteFunc(f.simDevices, func(d app.SimulatedDevice) bool { return d.Network == name })
	return nil
}

func (f *fakeSimulator) TargetSimulatedNetwork(name string) ([]string, error) {
	f.noteSim("target network " + name)
	f.simMu.Lock()
	defer f.simMu.Unlock()
	var out []string
	for _, d := range f.simDevices {
		if d.Network == name {
			out = append(out, app.SimulatedTargetOf(d))
		}
	}
	if out == nil {
		return nil, errors.New("no network of that name")
	}
	return out, nil
}

func (s *shell) openSim() *simDialog {
	s.t.Helper()
	s.push(&s.u.hdr.simulator)
	d := &s.u.sim
	s.settle("the simulator", func() bool { return d.open && d.read })
	return d
}

// A network is described, made with its progress shown and a way to stop it,
// kept whichever way the dialog is closed meanwhile, then started, stopped,
// searched, exported and deleted whole from its card.
func TestANetworkIsMadeAndDrivenFromItsCard(t *testing.T) {
	s := newShell(t, 1400)
	s.app.simNetwork = aSimulatedNetwork(t, "Lab", 50, 2)
	s.app.simDevices = []app.SimulatedDevice{{ID: "a", Name: "by-hand", Model: "linux-server", Address: "127.0.0.2", Port: 161}}
	s.app.simHold = make(chan struct{})
	d := s.openSim()

	s.push(&d.generate)
	f := d.network
	if f == nil {
		t.Fatal("the form did not open")
	}
	s.wants(s.u.tr.T("native.simnet.formTitle"), s.u.tr.T("native.simnet.memory", "size", 80))
	if !f.targets.Value || !f.live.Value || f.traps.Value || f.vpn.Value || f.outages.Value {
		t.Errorf("what a new network asks for: %+v", f.spec())
	}
	f.name.SetText("Lab")
	f.size.Selected, f.want = slices.Index(netSizes, 50), 2
	s.tick(&f.traps)
	s.tick(&f.vpn)
	s.frame()
	s.push(&f.create)
	s.settle("its progress", func() bool { j := s.u.nets.jobs["Lab"]; return j != nil && j.done == 3 && j.total == 50 })
	if d.network != nil || !slices.Contains(s.app.simCalls(), "network Lab 50 on 2 live true quiet true outages false vpn true traps true targets true auto false") {
		t.Errorf("asked %q", s.app.simCalls())
	}
	s.frame()
	s.wants(s.u.tr.T("native.simnet.starting", "count", 3, "total", 50))
	// The name is taken while it is being made.
	s.push(&d.generate)
	d.network.name.SetText("Lab")
	s.frame()
	s.wants(s.u.tr.T("native.simnet.nameTaken"))
	s.push(&d.network.create)
	if d.network == nil {
		t.Fatal("a name taken was made again")
	}
	s.push(&d.network.cancel)

	close(s.app.simHold)
	s.settle("made", func() bool { return s.u.nets.jobs["Lab"] == nil && len(d.devices) == 51 })
	s.frame()
	s.wants(s.u.tr.T("native.simnet.running", "count", 50, "total", 50), "by-hand")
	c := s.u.nets.card("Lab")
	if strings.Contains(s.drawn(), s.app.simNetwork[0].Name) {
		t.Error("the devices of a folded network are listed")
	}
	s.push(&c.fold)
	s.frame()
	s.wants(s.app.simNetwork[0].Name)
	s.push(&c.fold)

	// A search looks into the folded network too, and leaves the rest out.
	phone := s.app.simNetwork[slices.IndexFunc(s.app.simNetwork, func(x app.SimulatedDevice) bool { return x.Model == "ip-phone" })]
	d.find.SetText(phone.Name)
	s.frame()
	s.wants(phone.Name)
	if strings.Contains(s.drawn(), "by-hand") {
		t.Error("a device the search does not find is listed")
	}
	d.find.SetText("")
	s.frame()

	// One box has them all live by themselves, and says how often something breaks down in
	// the whole of it: each of its devices as many times more rarely.
	if !c.live.Value || c.mishaps.Selected != 0 {
		t.Errorf("made to live by itself: %v, breakdowns %d", c.live.Value, c.mishaps.Selected)
	}
	s.wants(s.u.tr.T("native.simpilot.title"), s.u.tr.T("native.simnet.mishaps.never"))
	c.mishaps.Choose(1)
	s.frame()
	s.settle("breakdowns every ten minutes", func() bool {
		return s.u.nets.jobs["Lab"] == nil && slices.Contains(s.app.simCalls(), "pilot network Lab true 10m0s") && c.mishaps.Selected == 1
	})
	s.tick(&c.live)
	s.settle("still", func() bool { return s.u.nets.jobs["Lab"] == nil && !d.devices[1].Pilot && !c.live.Value })
	if strings.Contains(s.drawn(), s.u.tr.T("native.simnet.mishaps.tenMinutes")) {
		t.Error("how often it breaks down is asked of a network that stays as it is")
	}

	// What broke down in it is counted on its card, and listed alone.
	s.app.simMu.Lock()
	hit := &s.app.simDevices[7]
	hit.Breakdowns = []simulator.RunningBreakdown{{Name: "x"}}
	s.app.simMu.Unlock()
	s.u.readSimulator(false)
	broken := s.u.tr.T("native.simnet.broken", "count", 1)
	s.settle("one broken down", func() bool { return strings.Contains(s.drawn(), broken) })
	s.push(&c.broken)
	s.frame()
	for _, dev := range d.devices {
		if got := dev.Network == "" || s.u.simListed(&dev) == (dev.ID == hit.ID); !got {
			t.Errorf("%s listed %v among what broke down", dev.Name, s.u.simListed(&dev))
		}
	}
	s.app.simMu.Lock()
	hit.Breakdowns = nil
	s.app.simMu.Unlock()
	s.u.readSimulator(false)
	s.settle("mended", func() bool { return !strings.Contains(s.drawn(), broken) && !s.u.nets.broken["Lab"] })
	if s.u.simListed(&d.devices[1]) {
		t.Error("the network is unfolded once nothing is broken down")
	}

	s.push(&c.stop)
	s.settle("stopped", func() bool { return s.u.nets.jobs["Lab"] == nil && !d.devices[1].Running })
	s.push(&c.start)
	s.settle("started", func() bool { return s.u.nets.jobs["Lab"] == nil && d.devices[1].Running })
	s.push(&c.export)
	if !d.asking || len(d.export) != 50 {
		t.Errorf("the export is of %d devices", len(d.export))
	}
	d.asking = false
	s.frame()
	s.push(&c.del)
	if slices.Contains(s.app.simCalls(), "delete network Lab") {
		t.Fatal("deleted without asking")
	}
	s.push(&c.del)
	s.settle("deleted", func() bool { return s.u.nets.jobs["Lab"] == nil && len(d.devices) == 1 })
}

// One that is being started can be given up, and is kept.
func TestAMakingIsStopped(t *testing.T) {
	s := newShell(t, 1400)
	s.app.simNetwork = aSimulatedNetwork(t, "Simulated network", 100, 3)
	s.app.simHold = make(chan struct{})
	d := s.openSim()
	s.push(&d.generate)
	s.push(&d.network.create)
	s.settle("its progress", func() bool { j := s.u.nets.jobs["Simulated network"]; return j != nil && j.done == 3 })
	// Closing the dialog changes nothing to it.
	s.press(key.NameEscape, 0)
	s.frame()
	if d.open {
		t.Fatal("Escape did not close the simulator")
	}
	s.openSim()
	s.push(&s.u.nets.card("Simulated network").cancel)
	s.settle("given up", func() bool { return len(s.u.nets.jobs) == 0 && len(d.devices) == 100 })
	s.push(&d.generate)
	if got := d.network.name.Text(); got != "Simulated network 2" {
		t.Errorf("the next one is called %q", got)
	}
}

// How many sites is within what the devices allow, and comes back to what was
// chosen when they allow it again.
func TestTheSitesFollowTheDevices(t *testing.T) {
	f := &netForm{want: 10}
	f.size = kit.Select{Selected: slices.Index(netSizes, 500)}
	f.siteChoices()
	if f.spec().Sites != 10 {
		t.Errorf("500 devices on %d sites", f.spec().Sites)
	}
	f.size.Selected = 0
	if got := f.siteChoices(); got[len(got)-1] == "10" || f.spec().Sites != simulator.NetworkSites(25, 10) {
		t.Errorf("25 devices: %q, %d chosen", got, f.spec().Sites)
	}
	f.size.Selected = len(netSizes) - 1
	f.siteChoices()
	if f.spec().Sites != 10 {
		t.Errorf("back to 500: %d sites", f.spec().Sites)
	}
}

// Its map is made once, with its subnets named, read at once and shown; deleting
// the network takes it away, and leaves the others.
func TestTheMapOfASimulatedNetwork(t *testing.T) {
	s, p := openMap(t)
	net := aSimulatedNetwork(t, "Lab", 50, 2)
	for i := range net {
		net[i].Running = true
	}
	s.app.simDevices = net
	first := p.shown().ID
	d := s.openSim()
	s.push(&s.u.nets.card("Lab").toMap)
	s.app.netMu.Lock()
	for _, x := range net {
		s.app.book.List = append(s.app.book.List, app.Target{Address: app.SimulatedTargetOf(x), Label: x.Name, Enabled: true})
	}
	s.app.netMu.Unlock()
	s.settle("its map", func() bool { return !d.open && p.shown().Name == "Lab" && p.askNow == "" })
	m := p.shown()
	if !m.Some || len(m.Devices) != 50 || s.u.network.view != netTopology {
		t.Errorf("the map: %+v", m)
	}
	city, _, _ := strings.Cut(net[0].Location, ",")
	want := city + " – " + s.u.tr.T("native.simnet.use.users")
	var prefix string
	for _, sub := range simulator.SiteSubnets(net[0].Site) {
		if sub.Use == "users" {
			prefix = sub.Prefix.String()
		}
	}
	if p.doc.Names[prefix] != want {
		t.Errorf("%s is called %q, want %q", prefix, p.doc.Names[prefix], want)
	}

	// Again: the same map.
	s.openSim()
	s.push(&s.u.nets.card("Lab").toMap)
	s.settle("again", func() bool { return !d.open && len(s.u.nets.jobs) == 0 })
	if len(p.doc.Maps) != 2 {
		t.Errorf("%d maps", len(p.doc.Maps))
	}
	s.openSim()
	c := s.u.nets.card("Lab")
	s.push(&c.del)
	s.push(&c.del)
	s.settle("gone", func() bool { return len(s.u.nets.jobs) == 0 && len(p.doc.Maps) == 1 })
	if p.shown().ID != first || p.doc.Names[prefix] != "" {
		t.Errorf("left: map %s, names %v", p.shown().ID, p.doc.Names)
	}
}

// Past forty targets a picker offers their groups and a search; a chip each up
// to there.
func TestChoosingAmongManyTargets(t *testing.T) {
	s := newShell(t, 1400)
	book := &app.TargetBook{Groups: []app.TargetGroup{{ID: "g", Name: "Lab"}, {ID: "h", Name: "Office"}}}
	var of []string
	for i := range 100 {
		at := fmt.Sprintf("127.20.1.%d:1161", i+1)
		book.List = append(book.List, app.Target{Address: at, Label: fmt.Sprintf("sw-%03d", i+1), Enabled: true})
		of = append(of, at)
	}
	for i, t := range of {
		book.Move(t, map[bool]string{true: "g", false: "h"}[i < 90])
	}
	s.app.book = book
	s.u.tab.Selected = indexOf(tabNetwork)
	s.u.network.view = netRoutes // the routes, whose devices are chosen among them
	s.frame()
	s.frame()
	p := &s.u.network.routes
	selected := func() []string { return p.pick.list(p.targets) }
	lab, office := "Lab · 90 of 90", "Office · 10 of 10"
	s.wants(lab, office)
	if strings.Contains(s.drawn(), "sw-001") {
		t.Errorf("a target of a group chosen whole is listed:\n%s", s.drawn())
	}
	s.push(p.pick.groups["g"])
	if got := selected(); !slices.Equal(got, of[90:]) {
		t.Errorf("a group left out: %q", got)
	}
	p.pick.find.SetText("sw-00")
	s.frame()
	s.push(p.pick.chips[of[4]])
	p.pick.find.SetText("")
	s.frame()
	if got := selected(); len(got) != 11 || got[0] != of[4] {
		t.Errorf("and one of its targets chosen: %q", got)
	}
	// The one chosen by itself is listed, those of the group chosen whole are not.
	s.wants("Lab · 1 of 90", "sw-005")
	if strings.Contains(s.drawn(), "sw-095") {
		t.Errorf("after a choice:\n%s", s.drawn())
	}
	p.pick.find.SetText("sw-")
	s.frame()
	s.wants(s.u.tr.T("native.pick.more", "count", 100-pickShown))
	s.push(&p.pick.all)
	if got := selected(); len(got) != 100 {
		t.Errorf("all: %d", len(got))
	}
	s.push(&p.pick.all)
	if got := selected(); len(got) != 0 {
		t.Errorf("none: %q", got)
	}
}
