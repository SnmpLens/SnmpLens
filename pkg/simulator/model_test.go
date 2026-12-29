package simulator

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/topology"

	"github.com/gosnmp/gosnmp"
)

// modelPresets names the bundled presets each model feeds. Every model is in
// it: a model added without saying what it answers is one nobody checked.
var modelPresets = map[string][]string{
	"linux-server":              {"interfaces.json", "port-traffic.json", "host-resources.json", "disk-space.json", "widget-tour.json"},
	"windows-server":            {"interfaces.json", "port-traffic.json", "host-resources.json", "disk-space.json"},
	"cisco-catalyst-24":         {"port-detail.json", "interfaces.json", "port-traffic.json", "switch-ports.json", "switch-drawing.json", "cisco-generic.json"},
	"cisco-catalyst-48":         {"interfaces.json", "port-traffic.json", "switch-ports.json", "cisco-generic.json"},
	"cisco-isr-4331":            {"interfaces.json", "port-traffic.json", "cisco-generic.json"},
	"cisco-catalyst-9300":       {"interfaces.json", "port-traffic.json", "switch-ports.json", "cisco-generic.json"},
	"aruba-2930f-24":            {"interfaces.json", "port-traffic.json", "switch-ports.json"},
	"ip-phone":                  {"interfaces.json", "port-traffic.json"},
	"juniper-ex4300":            {"interfaces.json", "port-traffic.json", "port-detail.json"},
	"cisco-catalyst-9200-stack": {"interfaces.json", "port-traffic.json", "switch-ports.json", "port-detail.json", "poe.json", "cisco-generic.json"},
	"vmware-esxi":               {"interfaces.json", "port-traffic.json", "host-resources.json", "disk-space.json"},
	"pfsense-firewall":          {"interfaces.json", "port-traffic.json", "host-resources.json", "disk-space.json"},
	"paloalto-pa3410":           {"interfaces.json", "port-traffic.json", "disk-space.json", "sensors.json"},
	"cisco-wlc-5520":            {"interfaces.json", "port-traffic.json"},
	"huawei-s5720":              {"interfaces.json", "port-traffic.json", "switch-ports.json", "port-detail.json"},
	"eaton-9px":                 {"ups.json", "interfaces.json", "port-traffic.json"},
	"qnap-ts873":                {"interfaces.json", "port-traffic.json", "host-resources.json", "disk-space.json"},
	"cisco-nexus-9300":          {"interfaces.json", "port-traffic.json", "port-detail.json"},
	"aruba-cx-6300":             {"interfaces.json", "port-traffic.json", "switch-ports.json", "port-detail.json", "poe.json"},
	"tplink-sg2218p":            {"interfaces.json", "port-traffic.json", "switch-ports.json", "port-detail.json", "poe-tplink.json"},
	"brocade-g620":              {"interfaces.json", "port-traffic.json", "port-detail.json"},
	"f5-bigip-4200":             {"interfaces.json", "port-traffic.json", "port-detail.json", "host-resources.json", "disk-space.json"},
	"truenas-scale":             {"interfaces.json", "port-traffic.json", "host-resources.json", "disk-space.json"},
	"axis-q1656":                {"interfaces.json", "port-traffic.json"},
	"meinberg-lantime":          {"interfaces.json", "port-traffic.json"},
	"ricoh-imc3000":             {"interfaces.json", "port-traffic.json"},
	"synology-nas":              {"interfaces.json", "port-traffic.json", "host-resources.json", "disk-space.json"},
	"apc-smart-ups":             {"ups.json", "ups-apc.json", "interfaces.json", "port-traffic.json"},
	"hp-laserjet":               {"interfaces.json", "port-traffic.json"},
	"environment-probe":         {"interfaces.json", "port-traffic.json"},
	"dell-idrac9":               {"interfaces.json", "port-traffic.json"},
	"hpe-ilo5":                  {"interfaces.json", "port-traffic.json"},
	"mikrotik-rb4011":           {"interfaces.json", "port-traffic.json", "host-resources.json", "disk-space.json"},
	"fortigate-60f":             {"interfaces.json", "port-traffic.json"},
	"unifi-u6-pro":              {"interfaces.json", "port-traffic.json", "host-resources.json", "disk-space.json"},
	"apc-rack-pdu":              {"interfaces.json", "port-traffic.json"},
}

func readPreset(t *testing.T, file string) preset.Preset {
	t.Helper()
	p, errs, err := preset.LoadFile(filepath.Join("..", "..", "presets", file))
	if err != nil || len(errs) > 0 {
		t.Fatalf("%s: %v %v", file, err, errs)
	}
	return p
}

// boundOn is a preset as binding it to a device of the model makes it, and what the
// device then answers.
func boundOn(t *testing.T, tr *tree, p preset.Preset) (preset.Preset, func(oid string) bool) {
	t.Helper()
	text := func(v any) string {
		if b, ok := v.([]byte); ok {
			return string(b)
		}
		return fmt.Sprint(v)
	}
	columns := map[string][]preset.Instance{}
	for _, walk := range preset.DiscoveryWalks(p) {
		column, err := parseOID(walk)
		if err != nil {
			t.Fatal(err)
		}
		for e := tr.next(column, nil); e != nil && e.oid.hasPrefix(column); e = tr.next(e.oid, nil) {
			columns[walk] = append(columns[walk], preset.Instance{Suffix: strings.TrimPrefix(e.oid[len(column):].String(), "."), Label: text(e.val.read(clock{}))})
		}
	}
	answers := func(oid string) bool {
		id, err := parseOID(oid)
		if err != nil {
			return false
		}
		e := tr.get(id)
		if e == nil {
			return false
		}
		_, words := e.val.read(clock{}).([]byte)
		return !words
	}
	return preset.Choose(preset.Expand(p, preset.Found(p, columns)), answers), answers
}

func sysObjectIDOf(t *testing.T, tr *tree) string {
	t.Helper()
	id, _ := parseOID(oidSysObjectID)
	e := tr.get(id)
	if e == nil {
		t.Fatal("no sysObjectID")
	}
	s, _ := e.val.read(clock{}).(string)
	return s
}

// Every OID a model's presets poll is one the model answers, for every
// instance the preset's own discovery walk finds on it. Read from the preset
// files themselves, so a preset that grows a widget a model cannot feed fails
// here rather than as an empty chart.
func TestEveryModelFeedsItsPresets(t *testing.T) {
	for _, m := range shipped() {
		files, ok := modelPresets[m.ID]
		if !ok {
			t.Errorf("%s: say in modelPresets which bundled presets it feeds", m.ID)
			continue
		}
		tr, err := newTree(m.build(Identity{Name: "dev-01", Seed: 42}))
		if err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		for _, file := range files {
			p, answers := boundOn(t, tr, readPreset(t, file))
			if errs := preset.Validate(p); len(errs) > 0 {
				t.Errorf("%s, %s: it cannot be bound: %v", m.ID, file, errs)
			}
			for _, w := range p.Widgets {
				reads := preset.PolledBy(w)
				if len(reads) == 0 && preset.TakesReadings(w.Kind) {
					t.Errorf("%s, %s, %q: it reads nothing", m.ID, file, w.Title)
				}
				for _, oid := range reads {
					if !answers(oid) {
						t.Errorf("%s, %s, %q: %s is not answered", m.ID, file, w.Title, oid)
					}
				}
			}
		}
	}
}

// ownModel is what each simulated device is proposed, by what it says it is, and what
// is left of it there: a preset has a widget for every make, and shows those the device
// answers.
var ownModel = map[string]struct{ file, shows string }{
	"linux-server":              {"server.json", "Availability 1, Processor 1, Memory 1, Disks 3"},
	"windows-server":            {"server.json", "Availability 1, Processor 1, Memory 1, Disks 2"},
	"dell-idrac9":               {"hardware-dell.json", "Availability 1, Overall health 1, Temperature 4, Fans 6, Power supplies 2, Disks 4, Volumes 2"},
	"hpe-ilo5":                  {"hardware-hpe.json", "Availability 1, Overall health 1, Storage 1, Temperature 4, Fans 6, Power supplies 2, Disks 4, Volumes 1, Memory 4"},
	"cisco-catalyst-24":         {"switch.json", "Availability 1, Processor 1, Memory 1, Ports 26, Inbound use 26, Outbound use 26, Inbound errors 26, Temperature 1, Fans 1, Power supplies 1"},
	"cisco-catalyst-48":         {"switch.json", "Availability 1, Processor 1, Memory 1, Ports 50, Inbound use 50, Outbound use 50, Inbound errors 50, Temperature 1, Fans 1, Power supplies 1"},
	"cisco-catalyst-9300":       {"switch.json", "Availability 1, Processor 1, Memory 1, Ports 29, Inbound use 29, Outbound use 29, Inbound errors 29, Temperature 1, Fans 3, Power supplies 2"},
	"aruba-2930f-24":            {"switch.json", "Availability 1, Processor 1, Memory 1, Ports 28, Inbound use 28, Outbound use 28, Inbound errors 28, Sensors 4"},
	"juniper-ex4300":            {"switch.json", "Availability 1, Processor 1, Memory 1, Ports 105, Inbound use 105, Outbound use 105, Inbound errors 105, Temperature 4, Fans 4, Power supplies 4, Stack members 2, Red alarms 1, Yellow alarms 1"},
	"cisco-catalyst-9200-stack": {"switch.json", "Availability 1, Processor 1, Memory 1, Ports 57, Inbound use 57, Outbound use 57, Inbound errors 57, Temperature 2, Fans 4, Power supplies 4, Stack members 2, Stack ring 1"},
	"cisco-isr-4331":            {"router.json", "Availability 1, Processor 1, Memory 1, Interfaces 4, Inbound use 4, Outbound use 4, Inbound errors 4, BGP neighbours 2, Temperature 3, Fans 3, Power supplies 1"},
	"mikrotik-rb4011":           {"router.json", "Availability 1, Processor 1, Memory 1, Interfaces 12, Inbound use 12, Outbound use 12, Inbound errors 12, Temperature 2"},
	"fortigate-60f":             {"firewall-fortigate.json", "Availability 1, Processor 1, Memory 1, Sessions 1, VPN tunnels 3, Interfaces 6, Inbound use 6, Outbound use 6, Inbound errors 6"},
	"pfsense-firewall":          {"firewall-pf.json", "Availability 1, Packet filter 1, States in use 1, States 1, Processor 1, Memory 1, Disks 1, Interfaces 7, Packets blocked 3, Inbound use 7, Outbound use 7, Inbound errors 7"},
	"vmware-esxi":               {"virtual-host.json", "Availability 1, Processor 1, Memory 1, Datastores 4, Hardware 11, Storage adapters 3, Uplinks 4, Inbound use 4, Outbound use 4, Events 0"},
	"unifi-u6-pro":              {"access-point-unifi.json", "Availability 1, Processor 1, Memory 1, Channel use 2, Stations 3"},
	"ip-phone":                  {"availability.json", "Availability 1"},
	"paloalto-pa3410":           {"firewall-paloalto.json", "Availability 1, Management processor 1, Data processor 1, Sessions in use 1, Sessions 1, New sessions 1, VPN users 1, VPN users allowed 1, Interfaces 16, Inbound use 16, Outbound use 16, Inbound errors 16, Memory and disks 5, Fans and power supplies 6, Temperature 3, Events 0"},
	"cisco-wlc-5520":            {"wireless-controller-cisco.json", "Availability 1, Processor 1, Memory 1, Access points joined 1, Clients of each network 3, RADIUS requests unanswered 2, Access points 24, Channel use, 5 GHz 24, Channel use, 2.4 GHz 24, Clients of each access point 24, Temperature 1, Interfaces 3, Events 0"},
	"huawei-s5720":              {"switch.json", "Availability 1, Processor 1, Memory 1, Ports 53, Inbound use 53, Outbound use 53, Inbound errors 53, Temperature 1, Fans 1, Power supplies 2"},
	"eaton-9px":                 {"ups.json", "Battery 1, Running on 1, Time on battery 1, Load 1, Charge remaining 1, Time remaining 1, Temperature 1, Availability 1, Battery trend 1, Load over a day 1"},
	"qnap-ts873":                {"nas-qnap.json", "Availability 1, Processor 1, Memory 1, Temperature 1, Storage pools 1, Volumes 2, Disk state 8, S.M.A.R.T. 8, Disk temperature 8, Fans 3, Power supplies 2, Interfaces 4"},
	"cisco-nexus-9300":          {"switch-nexus.json", "Availability 1, Processor 1, Memory 1, Both act as primary 1, Role in the pair 1, Peer heard 1, vPC 16, Configuration of the vPCs 16, Interfaces 38, Inbound use 38, Outbound use 38, Inbound errors 38, Temperature 4, Light received and sent 2, Fans 4, Modules and power supplies 2, Events 0"},
	"aruba-cx-6300":             {"switch.json", "Availability 1, Processor 1, Memory 1, Ports 28, Inbound use 28, Outbound use 28, Inbound errors 28, Temperature 3, Fans 4, Power supplies 2"},
	"tplink-sg2218p":            {"switch.json", "Availability 1, Processor 1, Memory 1, Ports 18, Inbound use 18, Outbound use 18, Inbound errors 18"},
	"brocade-g620":              {"switch-brocade.json", "Availability 1, Switch 1, Processor 1, Memory 1, Links to the other switches 2, Ports 26, Time spent waiting for credits 26, Damaged frames received 26, Frames thrown away 26, Temperature 3, Fans 3, Power supplies 2, Events 0"},
	"f5-bigip-4200":             {"load-balancer-f5.json", "Availability 1, Role in the pair 1, Configuration of the pair 1, Connections 1, Processor 1, Memory 1, New connections 1, Temperature 2, Virtual servers 2, Pools 2, Connections of each virtual server 2, Servers of the pools 7, Disks 4, Fans 4, Power supplies 2, Interfaces 11, Events 0"},
	"truenas-scale":             {"nas-truenas.json", "Availability 1, Processor 1, Memory 1, Read from memory 1, Volumes 5, Read by each pool 2, Written by each pool 2, Disk temperature 6, Interfaces 2, Events 0"},
	"axis-q1656":                {"camera-axis.json", "Availability 1, Processor 1, Memory 1, Storage 1, Image 1, Sound 1, Casing 1, Memory card 2, Temperature 3, Temperature state 3, Fans 1, Power supplies 1, Sent 1, Events 0"},
	"meinberg-lantime":          {"time-server-meinberg.json", "Availability 1, Satellite receiver 1, NTP 1, Requests 1, Satellites received 1, PTP accuracy 1, PTP clock 1, Temperature 1, Network ports 2, Power supplies 2, Fans 2, Events 0"},
	"ricoh-imc3000":             {"printer.json", "Availability 1, Printer 1, Pages printed 1, Supplies 5, Paper 5"},
	"synology-nas":              {"nas-synology.json", "Availability 1, Processor 1, Memory 1, System 1, Power supply 1, System fan 1, Processor fan 1, Temperature 1, Volumes 1, Space 2, Disk state 4, Disk temperature 4"},
	"apc-smart-ups":             {"ups-apc.json", "Battery 1, Running on 1, Battery to replace 1, Load 1, Charge remaining 1, Time remaining 1, Temperature 1, Availability 1, Battery trend 1, Load over a day 1"},
	"apc-rack-pdu":              {"pdu-apc.json", "Availability 1, Power 1, Load 1, Phases 1"},
	"hp-laserjet":               {"printer.json", "Availability 1, Printer 1, Pages printed 1, Supplies 1, Paper 2"},
	"environment-probe":         {"sensors.json", "Availability 1, Sensors 2, Temperature 1, Humidity 1"},
}

func TestEverySimulatedDeviceHasItsModel(t *testing.T) {
	list, err := preset.List(filepath.Join("..", "..", "presets"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range shipped() {
		tr, err := newTree(m.build(Identity{Name: "dev-01", Seed: 42}))
		if err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		services, _ := tr.get(oid{1, 3, 6, 1, 2, 1, 1, 7, 0}).val.read(clock{}).(int)
		bridged := 0
		if e := tr.get(oid{1, 3, 6, 1, 2, 1, 17, 1, 2, 0}); e != nil {
			bridged, _ = e.val.read(clock{}).(int)
		}
		device := preset.Device{SysObjectID: sysObjectIDOf(t, tr), Kind: topology.ServesAs(services, bridged), Answers: func(s string) bool {
			id, err := parseOID(s)
			if err != nil {
				t.Fatal(err)
			}
			e := tr.next(id, nil)
			return tr.get(id) != nil || e != nil && e.oid.hasPrefix(id)
		}}
		best, most := "availability.json", 0
		var also []string
		for _, in := range list {
			points, fits := preset.Fit(in.Match, device)
			switch {
			case !fits:
			case in.Match.Addition:
				also = append(also, in.File)
			case points == most:
				t.Errorf("%s: %s and %s are as much its own", m.ID, best, in.File)
			case points > most:
				best, most = in.File, points
			}
		}
		p, answers := boundOn(t, tr, readPreset(t, best))
		if errs := preset.Validate(p); len(errs) > 0 {
			t.Errorf("%s, %s: it cannot be bound: %v", m.ID, best, errs)
		}
		var shows []string
		for _, w := range p.Widgets {
			for _, oid := range preset.PolledBy(w) {
				if !answers(oid) {
					t.Errorf("%s, %s, %q: %s is not answered", m.ID, best, w.Title, oid)
				}
			}
			n := len(w.OIDs) + len(w.Calcs)
			if w.Kind == preset.KindTable {
				n = len(w.Rows)
			}
			shows = append(shows, fmt.Sprintf("%s %d", w.Title, n))
		}
		if want := ownModel[m.ID]; best != want.file || strings.Join(shows, ", ") != want.shows {
			t.Errorf("%q: {%q, %q}, // %d points, %v", m.ID, best, strings.Join(shows, ", "), most, also)
		}
	}
}

// The preset matched to Cisco equipment claims a simulated Catalyst and a
// simulated ISR, as it would the real ones — identified by their sysObjectID,
// read the way SnmpLens reads it when a target is added — and no other model.
func TestTheCiscoPresetClaimsTheSimulatedCiscos(t *testing.T) {
	prefixes := readPreset(t, "cisco-generic.json").Match.SysObjectIDPrefix
	if len(prefixes) == 0 {
		t.Fatal("cisco-generic.json claims nothing; the test reads the wrong shape")
	}
	for _, m := range shipped() {
		tr, err := newTree(m.build(Identity{Name: "dev-01", Seed: 1}))
		if err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		sysObjectID := sysObjectIDOf(t, tr)
		cisco := strings.HasPrefix(m.ID, "cisco-")
		if claimed := preset.MatchDepth(prefixes, sysObjectID) > 0; claimed != cisco {
			t.Errorf("%s (%s): the Cisco preset claims it: %v, want %v", m.ID, sysObjectID, claimed, cisco)
		}
	}
}

// Every model goes out over the wire whole: every value encodes and a walk
// visits every object a request may read. A value gosnmp cannot encode would
// otherwise fail the one response that carries it, as a timeout.
func TestEveryModelServesAWalk(t *testing.T) {
	for _, m := range shipped() {
		t.Run(m.ID, func(t *testing.T) {
			objects := m.build(Identity{Name: "dev-01", Seed: 7})
			a := startAgent(t, Config{Versions: []string{"v2c"}, Community: "public", Objects: objects})
			// Everything a request may read: the model's objects less those only a
			// notification carries, and the agent's own.
			readable := len(a.tree.Load().entries)
			g := connect(t, manager(a, gosnmp.Version2c, "public"))
			n := 0
			// Both subtrees a device answers in: LLDP-MIB lives under
			// iso.std.iso8802, outside .1.3.6.1, as it does on a real device.
			for _, root := range []string{".1.0.8802", ".1.3.6.1"} {
				if err := g.BulkWalk(root, func(gosnmp.SnmpPDU) error {
					n++
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			if n != readable {
				t.Errorf("walked %d objects of %d", n, readable)
			}
			res, err := g.Get([]string{".1.3.6.1.2.1.1.5.0"})
			if err != nil || text(res.Variables[0]) != "dev-01" {
				t.Errorf("sysName: %v, %v", res, err)
			}
			if s := a.Stats(); s.Faults != 0 {
				t.Errorf("%d answers failed to encode", s.Faults)
			}
		})
	}
}

// Every model makes a device: a category the interface files it under, and an
// engine ID in its vendor's MAC format.
func TestEveryModelMakesADevice(t *testing.T) {
	seen := map[string]bool{}
	for _, m := range Models() {
		if seen[m.ID] {
			t.Errorf("%s is listed twice", m.ID)
		}
		seen[m.ID] = true
		if m.Category == "" {
			t.Errorf("%s has no category", m.ID)
		}
		if _, err := NewEngineID(m.ID, "one"); err != nil {
			t.Errorf("%s: %v", m.ID, err)
		}
	}
}

// modelOf is the model whose ID is id.
func modelOf(t testing.TB, id string) model {
	t.Helper()
	m, ok := findModel(id)
	if !ok {
		t.Fatalf("%q is no model", id)
	}
	return m
}

// Two devices of one model are two different machines.
func TestTwoDevicesOfOneModelDiffer(t *testing.T) {
	one := modelOf(t, linuxServer).build(Identity{Name: "a", Seed: 1})
	two := modelOf(t, linuxServer).build(Identity{Name: "b", Seed: 2})
	mac := func(objects []Object) string {
		for _, o := range objects {
			if o.OID == "1.3.6.1.2.1.2.2.1.6.2" {
				return string(o.Value.read(clock{}).([]byte))
			}
		}
		return ""
	}
	if mac(one) == "" || mac(one) == mac(two) {
		t.Error("two simulated servers share eth0's MAC address")
	}
}
