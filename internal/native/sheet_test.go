package native

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
)

// aServer answers every section as a small server does.
func aServer(_ context.Context, _ string, section devicesheet.Section) (devicesheet.Sheet, error) {
	users, seconds, small, big := 2, 90*time.Second, 1024.0*1024, 512.0*1024*1024
	switch section {
	case devicesheet.System:
		return devicesheet.Sheet{System: &devicesheet.Facts{Name: "srv-web", Description: "Linux srv-web 6.8", Location: "rack A1", Vendor: "Acme",
			Model: "X1", Serial: "SN-77", Version: "6.8", Up: 26 * time.Hour, Agent: time.Hour, Users: &users, ListsProcesses: true, Bridges: true}}, nil
	case devicesheet.Hardware:
		return devicesheet.Sheet{Hardware: &devicesheet.Resources{Processors: []devicesheet.Processor{{Name: "Xeon", Load: 20}, {Name: "Xeon", Load: 60}},
			Formula: "(1.3.6.1.2.1.25.3.3.1.2.1 + 1.3.6.1.2.1.25.3.3.1.2.2) / 2",
			Memory:  []devicesheet.Store{{Name: "Physical memory", Size: 1000, Used: 700, Cache: 200, Formula: "1.3.6.1.4.1.2021.4.6.0 / 1.3.6.1.4.1.2021.4.5.0 * 100"}},
			Disks:   []devicesheet.Store{{Name: "/data", Size: 4000, Used: 3800}}}}, nil
	case devicesheet.Interfaces:
		return devicesheet.Sheet{Interfaces: &devicesheet.Ports{Reading: traffic.Read([]traffic.Row{portRead(1, "eth0", true, 0), portRead(2, "eth1", false, 0)}, time.Now(), nil),
			Also: map[int]devicesheet.PortAlso{1: {MAC: "02:00:00:00:00:01", MTU: 1500, Addresses: []string{"10.0.0.1/24", "fd00::1/64"}}}}}, nil
	case devicesheet.Processes:
		return devicesheet.Sheet{Processes: []devicesheet.Process{{PID: 1, Name: "init", Memory: &small, CPU: &seconds},
			{PID: 9, Name: "postgres", Path: "/usr/bin/postgres", Args: "-h 10.1.2.3", Running: true, Memory: &big}}, More: map[devicesheet.Section]bool{section: true}}, nil
	}
	return devicesheet.Sheet{}, errors.New("not asked")
}

// openedSheet is the sheet of core, opened from its panel in the Targets window.
func openedSheet(t *testing.T) *shell {
	t.Helper()
	s := openNetwork(t, netDiscovery)
	s.app.device = aServer
	s.u.m.started = true
	s.u.openTargets(true)
	s.frame()
	s.push(&s.u.targets.one.sheet)
	if !s.u.sheet.open {
		t.Fatal("the panel's button opens nothing")
	}
	s.settle("read", func() bool { return s.u.sheet.has[devicesheet.Interfaces] })
	return s
}

func (s *shell) wants(texts ...string) {
	s.t.Helper()
	drawn := s.drawn()
	for _, want := range texts {
		if !strings.Contains(drawn, want) {
			s.t.Errorf("%q is not drawn in %s", want, drawn)
		}
	}
}

// The sheet is read a section at a time, what it is first; the interfaces twice,
// since a rate needs two readings; a long list when its page is opened; and what
// the device does not give is named.
func TestADevicesSheetIsReadAsItIsShown(t *testing.T) {
	s := openedSheet(t)
	p := &s.u.sheet
	s.wants("srv-web — core", "Linux srv-web 6.8", "rack A1", "SN-77", "1d 2h", "2 processors together", "40.0 %", "50.0 %", "95.0 %",
		"500 B of 1000 B · 200 B of cache", "Interfaces (2)", "Not given by this device: Installed software.")
	if got := s.app.netCalls(); !slices.Equal(got, []string{"device 10.0.0.1 0", "device 10.0.0.1 1", "device 10.0.0.1 2"}) {
		t.Errorf("asked %q", got)
	}
	if !slices.Equal(p.pages, []int{sheetOverview, sheetInterfaces, sheetProcesses}) {
		t.Errorf("pages %v", p.pages)
	}
	if wait := time.Until(p.again); wait <= 0 || wait > firstRates {
		t.Errorf("the interfaces are read again in %v", wait)
	}
	p.again = time.Now()
	s.settle("the rates", func() bool { return p.rates[0].In.Bits != nil })
	if !p.again.IsZero() {
		t.Error("and again after that")
	}
	s.push(p.tabs.Option(1))
	s.wants("eth0", "to 10.9.9.9", "10.0.0.1/24, fd00::1/64", "02:00:00:00:00:01", "1.0 Gbit/s", "Down")
	s.push(p.tabs.Option(2))
	s.settle("the processes", func() bool { return p.has[devicesheet.Processes] })
	drawn := s.drawn()
	if big, small := strings.Index(drawn, "postgres"), strings.Index(drawn, "init"); big < 0 || small < big {
		t.Errorf("the largest is not first: %s", drawn)
	}
	s.wants("512.0 MiB", "1m 30s", "This device lists more than what was read")
	asked := len(s.app.netCalls())
	s.push(&p.refresh)
	s.settle("read again", func() bool { return !p.reading && len(p.queue) == 0 })
	if got := s.app.netCalls()[asked:]; len(got) != 4 {
		t.Errorf("read again: %q", got)
	}
	s.press(key.NameEscape, 0)
	if p.open || !s.u.targets.open {
		t.Error("Escape closes the sheet, and the targets stay")
	}
}

// Where the person says the device is reads as one line, whole, apart from what
// the device declares.
func TestTheSheetSaysWhereTheDeviceIs(t *testing.T) {
	s := openedSheet(t)
	if strings.Contains(s.drawn(), "Lyon") {
		t.Fatal("a place nobody gave")
	}
	s.app.book.SetPlace("10.0.0.1", app.TargetPlace{Site: "Lyon", Building: "B", Room: "Lab", Rack: "4", Unit: "38", Notes: "Ask before restarting."})
	s.u.openSheet("10.0.0.1", "")
	s.settle("read", func() bool { return s.u.sheet.has[devicesheet.Interfaces] })
	s.wants("Lyon · B · Lab · Rack 4 · U38", "Location declared", "rack A1", "Ask before restarting.")
	s.u.anon.on = true
	s.frame()
	if strings.Contains(s.drawn(), "Lyon") {
		t.Error("the place is drawn in Anonymous Mode")
	}
}

// A page opened while others wait is read before them, and closing the sheet
// gives up what is being read.
func TestTheSheetReadsWhatIsLookedAtFirst(t *testing.T) {
	s := openNetwork(t, netDiscovery)
	held, given := make(chan struct{}), make(chan struct{})
	s.app.device = func(ctx context.Context, device string, section devicesheet.Section) (devicesheet.Sheet, error) {
		if section == devicesheet.Hardware {
			select {
			case <-held:
			case <-ctx.Done():
				close(given)
				return devicesheet.Sheet{}, ctx.Err()
			}
		}
		return aServer(ctx, device, section)
	}
	s.u.openSheet("10.0.0.1", "")
	p := &s.u.sheet
	s.settle("the system", func() bool { return p.has[devicesheet.System] && p.reading })
	s.wants("srv-web", "Reading the device…")
	s.push(p.tabs.Option(2))
	if want := []devicesheet.Section{devicesheet.Hardware, devicesheet.Processes, devicesheet.Interfaces}; !slices.Equal(p.queue, want) {
		t.Errorf("waiting: %v", p.queue)
	}
	s.press(key.NameEscape, 0)
	select {
	case <-given:
	case <-time.After(5 * time.Second):
		t.Fatal("closed, it is still reading")
	}
	time.Sleep(20 * time.Millisecond)
	s.frame()
	if p.open || len(p.failed) != 0 || len(s.app.netCalls()) != 2 {
		t.Errorf("after closing: %v, %q", p.failed, s.app.netCalls())
	}
}

// A device that does not answer says so once, and is not asked for the rest; one
// that stops half way keeps what it gave.
func TestASheetSaysWhatCouldNotBeRead(t *testing.T) {
	s := openNetwork(t, netDiscovery)
	silent := true
	s.app.device = func(ctx context.Context, device string, section devicesheet.Section) (devicesheet.Sheet, error) {
		if silent {
			return devicesheet.Sheet{}, errors.New("10.0.0.1: request timeout")
		}
		sheet, err := aServer(ctx, device, section)
		if section == devicesheet.Hardware {
			err = errors.New("the walk stopped")
		}
		return sheet, err
	}
	s.u.openSheet("10.0.0.1", "")
	p := &s.u.sheet
	s.settle("an answer", func() bool { return len(p.failed) > 0 })
	s.wants("10.0.0.1: request timeout")
	if got := s.app.netCalls(); len(got) != 1 {
		t.Errorf("asked %q", got)
	}
	silent = false
	s.push(&p.refresh)
	s.settle("read", func() bool { return p.has[devicesheet.Interfaces] })
	s.wants("srv-web", "the walk stopped", "/data")
	if strings.Contains(s.drawn(), "Not given") {
		t.Error("what was not read is said not to be given")
	}
}

// What is ticked becomes a session of its share, with a band; what no formula
// says cannot be ticked, nor anything on a device that is not polled.
func TestADevicesResourcesAreWatched(t *testing.T) {
	s := openedSheet(t)
	p := &s.u.sheet
	if len(p.ticks) != 2 {
		t.Fatalf("%d can be ticked", len(p.ticks))
	}
	for formula := range p.ticks {
		s.push(clickOf(p.ticks, formula))
	}
	s.push(&p.keep)
	if p.watch == nil {
		t.Fatal("nothing asked")
	}
	s.wants("Processors, Physical memory")
	s.press(key.NameEscape, 0)
	if p.watch != nil || !p.open {
		t.Fatal("Escape closes the question and nothing else")
	}
	s.push(&p.keep)
	p.watch.limit.SetText("85,5")
	s.push(&p.watch.save)
	s.settle("watched", func() bool { return slices.Contains(s.said, "2 resources of core watched: see the Monitor tab.") })
	f := s.app.forms[0]
	if f.Name != "Resources of core" || !slices.Equal(f.Targets, []string{"10.0.0.1"}) || f.IntervalMs != 60000 || len(f.Calcs) != 2 {
		t.Errorf("%+v", f)
	}
	for _, v := range f.Calcs {
		if b := f.Thresholds[v.Key]; b == nil || *b.Max != 85.5 || b.ForSeconds != 300 || !b.AlertEnabled || v.Unit != "%" {
			t.Errorf("%s: %+v", v.Name, b)
		}
		if _, err := calc.Parse(v.Formula); err != nil {
			t.Error(err)
		}
	}
	if len(p.ticked) != 0 {
		t.Error("still ticked")
	}
}

// A device a discovery found is read with the profile it answered to, and added
// with it; a neighbour of the port map and one of the network map open theirs,
// and one listed with a port is that target.
func TestTheSheetOpensWhereADeviceIsNamed(t *testing.T) {
	s := openNetwork(t, netDiscovery)
	s.app.device = aServer
	d := &s.u.network
	d.cidr.SetText("10.0.0.0/29")
	s.push(&d.scan)
	s.settle("found", func() bool { return d.scanned })
	s.push(d.sheets["10.0.0.9"])
	p := &s.u.sheet
	s.settle("read", func() bool { return p.has[devicesheet.Hardware] })
	if got := s.app.netCalls(); !slices.Contains(got, "device 10.0.0.9 0 p-edge") {
		t.Errorf("asked %q", got)
	}
	if len(p.ticks) != 0 {
		t.Error("a device that is no target can be ticked")
	}
	s.push(&p.add)
	i := len(s.app.book.List) - 1
	if added := s.app.book.List[i]; added.Address != "10.0.0.9" || added.Label != "srv-web" || s.app.book.Profile("10.0.0.9") != "p-edge" {
		t.Errorf("added %+v with %q", added, s.app.book.Profile("10.0.0.9"))
	}
	if listed, enabled := p.isTarget(); !listed || !enabled {
		t.Error("added, it is no target")
	}
	s.press(key.NameEscape, 0)

	s.app.book.List[1].Address = "10.0.0.5:1161"
	s.app.ports = portmap.Map{Ports: []portmap.Port{{Name: "Gi0/1", Up: true, Neighbour: &portmap.Neighbour{Name: "ap", Address: "10.0.0.5"}}}}
	d.view.Selected = netPorts
	s.frame()
	s.push(&d.ports.scan)
	s.settle("mapped", func() bool { return d.ports.result != nil })
	s.frame()
	s.push(d.ports.sheets["10.0.0.5"])
	if !p.open || p.device != "10.0.0.5:1161" {
		t.Errorf("a neighbour opens %q", p.device)
	}
	s.press(key.NameEscape, 0)

	d.view.Selected = netTopology
	s.settle("drawn", func() bool { return d.topo.pos != nil })
	d.topo.selected = topology.WalkedAs("10.0.0.1")
	s.frame()
	s.push(&d.topo.sheet)
	if !p.open || p.device != "10.0.0.1" {
		t.Errorf("a device of the map opens %q", p.device)
	}
}

// From the interfaces, the same device is followed in the Network tab.
func TestTheSheetLeadsToTheNetworkTab(t *testing.T) {
	s := openedSheet(t)
	s.app.traffic = func(string, *traffic.Reading) (*traffic.Reading, error) {
		return traffic.Read([]traffic.Row{portRead(1, "Gi0/1", true, 0)}, time.Now(), nil), nil
	}
	n := &s.u.network
	n.traffic.device.Selected, n.ports.sw.Selected = 1, 1
	s.push(s.u.sheet.tabs.Option(1))
	s.push(&s.u.sheet.traffic)
	s.frame()
	if s.u.sheet.open || s.u.targets.open || n.view.Selected != netTraffic || !n.traffic.on || n.traffic.of != "10.0.0.1" {
		t.Errorf("the traffic of %q, view %d", n.traffic.of, n.view.Selected)
	}
	s.u.openSheet("10.0.0.1", "")
	s.settle("read", func() bool { return s.u.sheet.has[devicesheet.Interfaces] })
	s.push(s.u.sheet.tabs.Option(1))
	s.push(&s.u.sheet.ports)
	s.frame()
	if n.view.Selected != netPorts || n.ports.switchChosen() != "10.0.0.1" {
		t.Errorf("the port map of %q", n.ports.switchChosen())
	}
}

// Each page is written as a table, its figures in full; what is drawn is masked
// in Anonymous Mode and what is written is not.
func TestTheSheetIsExportedAndMasked(t *testing.T) {
	s := openedSheet(t)
	p := &s.u.sheet
	path := filepath.Join(t.TempDir(), "sheet.csv")
	s.u.files = &fakeDialogs{path: path}
	s.u.setAnonymous(true)
	s.push(p.tabs.Option(2))
	s.settle("the processes", func() bool { return p.has[devicesheet.Processes] })
	for i, want := range [][]string{
		{"section,name,value,used(bytes),size(bytes),used(%)", "system,Name,srv-web,,,", "processor,2,Xeon,,,60", "memory,Physical memory,,500,1000,50", "disk,/data,,3800,4000,95"},
		{"eth0,1,to 10.9.9.9,up,1000000000,", ",10.0.0.1/24 fd00::1/64,02:00:00:00:00:01,1500"},
		{"1,init,,,false,90,1048576", "9,postgres,/usr/bin/postgres,'-h 10.1.2.3,true,,536870912"},
	} {
		s.push(p.tabs.Option(i))
		drawn := s.drawn()
		for _, secret := range []string{"srv-web", "core", "SN-77", "rack A1", "Acme", "Xeon", "10.9.9.9", "10.0.0.1", "02:00:00:00:00:01", "10.1.2.3"} {
			if strings.Contains(drawn, secret) {
				t.Errorf("page %d draws %q", i, secret)
			}
		}
		said := len(s.said)
		s.push(&p.csv)
		s.settle("saved", func() bool { return len(s.said) > said })
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range want {
			if !strings.Contains(string(body), line) {
				t.Errorf("page %d: %q is not in %s", i, line, body)
			}
		}
	}
}
