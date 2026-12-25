package simulator

import (
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// made is a network with an address and a community for each of its devices, as
// the application gives them.
func made(t *testing.T, spec NetworkSpec) Network {
	t.Helper()
	if spec.Free == nil {
		spec.Free = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	}
	n, err := GenerateNetwork(spec)
	if err != nil {
		t.Fatalf("%d devices on %d sites: %v", spec.Devices, spec.Sites, err)
	}
	count := map[int]int{}
	for i := range n.Devices {
		d := &n.Devices[i]
		count[d.Site]++
		d.Address = netip.AddrFrom4([4]byte{127, 20, byte(d.Site), byte(count[d.Site])}).String()
		d.Port, d.Versions, d.Community = 1161, []string{"v2c"}, "public"
	}
	return n
}

// Whatever is asked for, the devices are as many, every one can be started, and
// every cable goes into a port that is there and free.
func TestANetworkOfAnySizeFitsTogether(t *testing.T) {
	type size struct{ devices, sites int }
	sizes := []size{{10, 1}, {10, 2}, {10, 12}, {17, 1}, {25, 3}, {60, 1}, {61, 12}, {100, 4}, {200, 1}, {201, 1}, {300, 2}, {400, 8}, {500, 1}, {500, 3}, {500, 12}}
	var wg sync.WaitGroup
	slot := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, s := range sizes {
		wg.Go(func() {
			slot <- struct{}{}
			defer func() { <-slot }()
			n := made(t, NetworkSpec{Name: "Campus", Devices: s.devices, Sites: s.sites, Quiet: true, Outages: true, Seed: uint64(i)})
			if len(n.Devices) != s.devices || len(n.Links) < s.devices-1 || len(n.Sites) != NetworkSites(s.devices, s.sites) {
				t.Errorf("%+v: %d devices, %d cables, %d sites", s, len(n.Devices), len(n.Links), len(n.Sites))
			}
			names := map[string]bool{}
			for _, d := range n.Devices {
				if err := d.Validate(); err != nil {
					t.Errorf("%+v: %s: %v", s, d.Name, err)
				}
				if names[d.Name] {
					t.Errorf("%+v: two devices are named %s", s, d.Name)
				}
				names[d.Name] = true
			}
			if err := CheckLinks(n.Devices, n.Links); err != nil {
				t.Errorf("%+v: %v", s, err)
			}
			// All of them together, and every device in it.
			if plan := PlanBench(n.Devices, n.Links); len(plan) != s.devices {
				t.Errorf("%+v: %d devices are cabled", s, len(plan))
			}
		})
	}
	wg.Wait()
}

// A site's subnets are its own: no address is given twice in a network, and
// every device with one address has one of its site's.
func TestEverySiteHasSubnetsOfItsOwn(t *testing.T) {
	n := made(t, NetworkSpec{Name: "Campus", Devices: 300, Sites: 4, Seed: 3})
	plan := PlanBench(n.Devices, n.Links)
	taken := map[netip.Addr]string{}
	for _, d := range n.Devices {
		w := plan[d.ID]
		if !w.Mgmt.IsValid() {
			if !slices.Contains([]string{"cisco-catalyst-9300", "cisco-isr-4331", "fortigate-60f", "windows-server", "linux-server", "synology-nas"}, d.Model) {
				t.Errorf("%s has no address on the bench", d.Name)
			}
			continue
		}
		if b := w.Mgmt.Addr().As4(); int(b[1]) != 35+d.Site {
			t.Errorf("%s, at site %d, is given %s", d.Name, d.Site, w.Mgmt)
		}
		if other := taken[w.Mgmt.Addr()]; other != "" {
			t.Errorf("%s and %s are both %s", d.Name, other, w.Mgmt)
		}
		taken[w.Mgmt.Addr()] = d.Name
		if w.GatewayMAC == nil {
			t.Errorf("nothing routes for %s", d.Name)
		}
	}
	// The router is what the core switch's default route names, at every site.
	for _, s := range n.Sites {
		var core, router Device
		for _, d := range n.Devices {
			if d.Site != s.Site {
				continue
			}
			switch d.Model {
			case "cisco-catalyst-9300":
				core = d
			case "cisco-isr-4331", "fortigate-60f":
				if router.ID == "" { // a large site has a second one
					router = d
				}
			}
		}
		core.Wiring, router.Wiring = plan[core.ID], plan[router.ID]
		at := hostIn(benchPrefix(s.Site, 1), 254)
		if under(viewOf(t, router, ""), "1.3.6.1.2.1.4.20.1.2")[at.String()] == nil {
			t.Errorf("%s does not answer at %s", router.Name, at)
		}
		found := false
		for inst := range under(viewOf(t, core, ""), "1.3.6.1.2.1.4.22.1.2") {
			found = found || strings.HasSuffix(inst, "."+at.String())
		}
		if !found {
			t.Errorf("%s has no ARP entry for %s", core.Name, at)
		}
	}
}

// A quiet device neither hears nor is heard, by LLDP and by CDP, and its switch
// has learnt its MAC all the same. Nothing invented is on the other ports.
func TestAQuietDeviceIsKnownByItsMACAlone(t *testing.T) {
	n := made(t, NetworkSpec{Name: "Campus", Devices: 40, Sites: 1, Quiet: true, Seed: 1})
	plan := PlanBench(n.Devices, n.Links)
	byID, quiet := map[string]*Device{}, 0
	for i := range n.Devices {
		d := &n.Devices[i]
		d.Wiring = plan[d.ID]
		byID[d.ID] = d
	}
	for _, l := range n.Links {
		for _, e := range [][2]LinkEnd{{l.A, l.B}, {l.B, l.A}} {
			d, sw := byID[e[0].Device], byID[e[1].Device]
			if !d.Quiet {
				continue
			}
			quiet++
			if got := lldpHeard(viewOf(t, *d, "")); len(got) != 0 {
				t.Errorf("%s hears %v", d.Name, got)
			}
			for _, h := range lldpHeard(viewOf(t, *sw, "")) {
				if h.name == d.Name {
					t.Errorf("%s hears %s, which says nothing", sw.Name, d.Name)
				}
				if h.addr == "" {
					t.Errorf("%s hears %s, which is nowhere", sw.Name, h.name)
				}
			}
			if len(plan[sw.ID].Ports[e[1].Port].Behind) == 0 {
				t.Errorf("%s has learnt nothing on %s", sw.Name, e[1].Port)
			}
		}
	}
	if quiet == 0 {
		t.Fatal("no device of the network is quiet")
	}
}

// A device in an outage is silent for as long as it says, once a period, and
// not at the same moment as another.
func TestAnOutageComesOnceAPeriod(t *testing.T) {
	f := Faults{OutageSec: 60, OutageEverySec: 600}
	if err := f.Check(); err != nil {
		t.Fatal(err)
	}
	start := time.Unix(1_800_000_000, 0)
	const periods = 50
	began := map[uint64][]int{}
	for device := uint64(1); device <= 2; device++ {
		silent, was := 0, false
		for s := range 600 * periods {
			out := f.out(start.Add(time.Duration(s)*time.Second), device)
			if out {
				silent++
			}
			if out && !was {
				began[device] = append(began[device], s)
			}
			was = out
		}
		if silent < 60*(periods-1) || silent > 60*(periods+1) || len(began[device]) < periods-1 {
			t.Errorf("device %d was silent %d s, in %d outages of %d periods", device, silent, len(began[device]), periods)
		}
	}
	if slices.Equal(began[1], began[2]) {
		t.Error("two devices stop answering together")
	}
	for _, bad := range []Faults{{OutageSec: 60}, {OutageEverySec: 60}, {OutageSec: 2, OutageEverySec: 60}, {OutageSec: 60, OutageEverySec: 90}, {OutageSec: 60, OutageEverySec: 1e6}} {
		if bad.Check() == nil {
			t.Errorf("%+v is accepted", bad)
		}
	}
}

// The subnets a site is said to have are the ones its devices are on.
func TestTheSubnetsOfASite(t *testing.T) {
	uses := map[string]bool{}
	for _, s := range SiteSubnets(7) {
		if uses[s.Use] {
			t.Errorf("two subnets for %s", s.Use)
		}
		uses[s.Use] = true
		if !isBench(7, s.Prefix) {
			t.Errorf("%s is not of the bench", s.Prefix)
		}
	}
	if len(uses) != len(c9300VLANs) || uses[""] {
		t.Errorf("the uses named: %v", uses)
	}
}
