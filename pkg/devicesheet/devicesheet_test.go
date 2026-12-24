package devicesheet

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

// cell is a varbind of the type its value has in an agent.
func cell(v any) gosnmp.SnmpPDU {
	switch v := v.(type) {
	case string:
		return gosnmp.SnmpPDU{Type: gosnmp.OctetString, Value: []byte(v)}
	case []byte:
		return gosnmp.SnmpPDU{Type: gosnmp.OctetString, Value: v}
	}
	return gosnmp.SnmpPDU{Type: gosnmp.Integer, Value: v}
}

func oid(s string) gosnmp.SnmpPDU {
	return gosnmp.SnmpPDU{Type: gosnmp.ObjectIdentifier, Value: "." + s}
}

// row is one of the table entry, its cells by arc.
func row(entry, instance string, cells map[int]any) Row {
	r := Row{Instance: instance, Cells: map[string]gosnmp.SnmpPDU{}}
	for arc, v := range cells {
		p, ok := v.(gosnmp.SnmpPDU)
		if !ok {
			p = cell(v)
		}
		r.Cells[entry+strconv.Itoa(arc)] = p
	}
	return r
}

func objects(of map[string]any) map[string]gosnmp.SnmpPDU {
	out := map[string]gosnmp.SnmpPDU{}
	for o, v := range of {
		p, ok := v.(gosnmp.SnmpPDU)
		if !ok {
			p = cell(v)
		}
		out[o] = p
	}
	return out
}

const storageType = "1.3.6.1.2.1.25.2.1."

// Linux counts as used the memory it keeps its disks' contents in and gives
// back when asked: 98 % by its agent is 40 % of what anything holds.
func TestMemoryWithoutTheCache(t *testing.T) {
	store := func(i, kind, name string, size, used int) Row {
		return row(hrStorage, i, map[int]any{2: oid(storageType + kind), 3: name, 4: 1024, 5: size, 6: used})
	}
	h := readResources(Answer{Tables: [][]Row{{
		store("1", "2", "Physical memory", 1000, 980),
		store("6", "1", "Memory buffers", 1000, 80),
		store("7", "1", "Cached memory", 500, 500),
		store("8", "1", "Shared memory", 40, 40),
		store("10", "3", "Swap space", 200, 0),
	}}})
	if len(h.Memory) != 2 || len(h.Disks) != 0 {
		t.Fatalf("%+v", h)
	}
	m := h.Memory[0]
	if use, ok := m.Use(); !ok || use != 40 || m.Cache != 580*1024 {
		t.Errorf("%v %% of %+v", use, m)
	}
	if want := "(" + hrStorage + "6.1 - " + hrStorage + "6.6 - " + hrStorage + "6.7) / " + hrStorage + "5.1 * 100"; m.Formula != want {
		t.Errorf("followed by %s", m.Formula)
	}
	if use, ok := h.Memory[1].Use(); !ok || use != 0 {
		t.Errorf("swap at %v", use)
	}

	// An agent that leaves the cache out of what is used has it taken off
	// once, not twice.
	h = readResources(Answer{Tables: [][]Row{{
		store("1", "2", "Physical memory", 1000, 300),
		store("7", "1", "Cached memory", 500, 500),
	}}})
	if use, _ := h.Memory[0].Use(); use != 30 || strings.Contains(h.Memory[0].Formula, "6.7") {
		t.Errorf("%v %%, %s", use, h.Memory[0].Formula)
	}
}

// A disk past 2^31 units is sent as a negative number, which a formula reads as
// one: it is shown, and not offered to be followed. A drive with nothing in it
// has no share, and Windows' name for a disk loses its serial number.
func TestDisksAsAgentsGiveThem(t *testing.T) {
	disk := func(i, kind, name string, unit, size, used int) Row {
		return row(hrStorage, i, map[int]any{2: oid(storageType + kind), 3: name, 4: unit, 5: size, 6: used})
	}
	h := readResources(Answer{Tables: [][]Row{{
		disk("1", "4", "C:\\ Label:System  Serial Number 7c2f9a10", 4096, 1000, 250),
		disk("2", "7", "E:\\", 0, 0, 0),
		disk("3", "4", "/srv", 4096, -1294967296, 1500000000),
		disk("4", "10", "/mnt/share", 4096, 100, 99),
		disk("5", "1", "Something else", 1, 1, 1),
	}}})
	if len(h.Disks) != 4 {
		t.Fatalf("%+v", h.Disks)
	}
	if d := h.Disks[0]; d.Name != `C:\ System` || d.Size != 4096000 || d.Formula == "" {
		t.Errorf("%+v", d)
	}
	if _, ok := h.Disks[1].Use(); ok || h.Disks[1].Formula != "" {
		t.Errorf("an empty drive: %+v", h.Disks[1])
	}
	if d := h.Disks[2]; d.Size != 3e9*4096 || d.Formula != "" {
		t.Errorf("a disk of 12 TB: %+v", d)
	} else if use, _ := d.Use(); use != 50 {
		t.Errorf("a disk of 12 TB at %v %%", use)
	}
}

// Where the standard table is missing, the vendors' own are read: Cisco's
// processors with the memory beside them, its pools otherwise, net-snmp's
// memory, and Fortinet's percentages.
func TestTheVendorsOwnTables(t *testing.T) {
	cpu := func(i string, cells map[int]any) Row { return row(ciscoCPU, i, cells) }
	pools := []Row{row(ciscoPool, "1", map[int]any{2: "Processor", 5: 30, 6: 70}), row(ciscoPool, "2", map[int]any{2: "I/O", 5: 0, 6: 0})}

	h := readResources(Answer{Tables: [][]Row{nil, nil, {
		cpu("1", map[int]any{4: 90, 7: 12, 12: 1000, 13: 3000}),
		cpu("2", map[int]any{4: 20}), // an older IOS
	}, pools}})
	if len(h.Processors) != 2 || h.Processors[0].Load != 12 || h.Processors[1].Load != 20 ||
		h.Formula != "("+ciscoCPU+"7.1 + "+ciscoCPU+"4.2) / 2" {
		t.Errorf("%+v by %s", h.Processors, h.Formula)
	}
	if len(h.Memory) != 1 || h.Memory[0].Size != 4000*1024 || h.Memory[0].Used != 1000*1024 {
		t.Errorf("%+v", h.Memory)
	}
	h = readResources(Answer{Tables: [][]Row{nil, nil, {cpu("1", map[int]any{7: 5})}, pools}})
	if len(h.Memory) != 1 || h.Memory[0].Name != "Processor" || h.Formula != ciscoCPU+"7.1" {
		t.Errorf("%+v by %s", h.Memory, h.Formula)
	}

	h = readResources(Answer{Objects: objects(map[string]any{ucd + "4.5.0": 1000, ucd + "4.6.0": 200, ucd + "4.14.0": 100, ucd + "4.15.0": 300,
		ucd + "10.1.3.1": "0.42", ucd + "10.1.3.2": "1.00", ucd + "10.1.3.3": "2.5"})})
	if use, ok := h.Memory[0].Use(); !ok || use != 40 {
		t.Errorf("net-snmp's memory at %v %%: %+v", use, h.Memory)
	}
	if h.Average == nil || *h.Average != [3]float64{0.42, 1, 2.5} {
		t.Errorf("average %v", h.Average)
	}

	h = readResources(Answer{Objects: objects(map[string]any{fortinet + "3.0": 8, fortinet + "4.0": 52, fortinet + "5.0": 2000,
		fortinet + "6.0": 0, fortinet + "7.0": 0})})
	if use, _ := h.Memory[0].Use(); len(h.Processors) != 1 || use != 52 || len(h.Disks) != 0 || h.Average != nil {
		t.Errorf("a FortiGate without a disk: %+v", h)
	}

	if (Sheet{Hardware: readResources(Answer{})}).Has(Hardware) {
		t.Error("a device that answers nothing has resources")
	}
}

// More processors than a formula may read are shown and not followed.
func TestManyProcessors(t *testing.T) {
	var rows []Row
	for i := range 40 {
		rows = append(rows, row(hrProcessor, strconv.Itoa(196608+i), map[int]any{2: i}))
	}
	if h := readResources(Answer{Tables: [][]Row{nil, rows}}); len(h.Processors) != 40 || h.Formula != "" {
		t.Errorf("%d processors, %q", len(h.Processors), h.Formula)
	}
}

// What a device is: the first chassis, the others of its stack, and the
// machine's uptime rather than its agent's.
func TestWhatADeviceIs(t *testing.T) {
	part := func(i string, class int, model, serial string) Row {
		return row(entity, i, map[int]any{2: "a part", 5: class, 10: "17.9.4a", 11: serial, 12: "Cisco Systems, Inc.", 13: model})
	}
	f := readFacts(Answer{
		Objects: objects(map[string]any{sysName: "core\x00", sysDescr: []byte("R\xe9seau"), sysObjectID: oid("1.3.6.1.4.1.9.1.2500"),
			sysUpTime: 6000, hostUptime: 8_640_000, hostUsers: 0}),
		Tables: [][]Row{{part("1", 11, "C9300-STACK", ""), part("1000", 3, "C9300-24T", "FOC1"), part("1001", 9, "NM-8X", "FOC9"),
			part("2000", 3, "C9300-48T", "FOC2")}, nil, {row(hrInstalled, "1", map[int]any{2: "x"})}},
	})
	if f.Name != "core" || f.Description != "Réseau" || f.Vendor != "ciscoSystems" {
		t.Errorf("%+v", f)
	}
	if f.Model != "C9300-24T" || f.Serial != "FOC1" || !slices.Equal(f.Units, []Unit{{"C9300-48T", "FOC2", "17.9.4a"}}) {
		t.Errorf("%s %s, and %v", f.Model, f.Serial, f.Units)
	}
	if f.Up != 24*time.Hour || f.Agent != time.Minute {
		t.Errorf("up %v, its agent %v", f.Up, f.Agent)
	}
	if f.Users == nil || *f.Users != 0 || f.Running != nil || f.ListsProcesses || !f.ListsSoftware {
		t.Errorf("%+v", f)
	}
	// No ENTITY-MIB: what the vendor's own says.
	f = readFacts(Answer{Objects: objects(map[string]any{sysName: "nas", "1.3.6.1.4.1.6574.1.5.1.0": "DS920+",
		"1.3.6.1.4.1.6574.1.5.2.0": "20B0", "1.3.6.1.4.1.6574.1.5.3.0": "DSM 7.2"})})
	if f.Model != "DS920+" || f.Serial != "20B0" || f.Version != "DSM 7.2" {
		t.Errorf("%+v", f)
	}
}

// An interface has its addresses of both families with their prefix, from the
// old table and the new, each once.
func TestTheAddressesOfAnInterface(t *testing.T) {
	ip := func(s string) gosnmp.SnmpPDU { return gosnmp.SnmpPDU{Type: gosnmp.IPAddress, Value: s} }
	prefix := "1.3.6.1.2.1.4.32.1.5."
	p := readPorts(Answer{At: time.Now(), Tables: [][]Row{
		{row(ifEntry, "1", map[int]any{2: "eth0", 4: 1500, 6: []byte{2, 0, 0, 0, 0, 1}}), row(ifEntry, "2", map[int]any{2: "eth1", 6: make([]byte, 6)})},
		{row(ipAddr, "10.0.0.5", map[int]any{2: 1, 3: ip("255.255.255.0")}), row(ipAddr, "10.9.9.9", map[int]any{2: 7, 3: ip("255.0.0.0")}),
			row(ipAddr, "192.0.2.1", map[int]any{2: 2, 3: ip("255.0.255.0")})},
		{
			row(ipAddress, "1.4.10.0.0.5", map[int]any{3: 1, 4: 1, 5: oid(prefix + "1.1.4.10.0.0.0.24")}),
			row(ipAddress, "1.4.10.0.0.255", map[int]any{3: 1, 4: 3, 5: oid(prefix + "1.1.4.10.0.0.0.24")}), // the broadcast
			row(ipAddress, "2.16.32.1.13.184.0.0.0.0.0.0.0.0.0.0.0.1", map[int]any{3: 1, 4: 1, 5: oid("0.0")}),
			row(ipAddress, "4.20.254.128.0.0.0.0.0.0.0.0.0.0.0.0.0.9.0.0.0.1", map[int]any{3: 1, 4: 1, 5: oid(prefix + "1.4.16.254.128.0.0.0.0.0.0.0.0.0.0.0.0.0.0.64")}),
			row(ipAddress, "1.4.192.0.2.1", map[int]any{3: 2, 4: 1, 5: oid(prefix + "2.1.4.192.0.2.0.28")}),
			row(ipAddress, "1.300.1", map[int]any{3: 1, 4: 1}),
		},
	}})
	if got, want := p.Also[1].Addresses, []string{"10.0.0.5/24", "2001:db8::1", "fe80::9/64"}; !slices.Equal(got, want) {
		t.Errorf("eth0 has %q", got)
	}
	if got := p.Also[2].Addresses; !slices.Equal(got, []string{"192.0.2.1/28"}) {
		t.Errorf("eth1 has %q", got)
	}
	if p.Also[1].MAC != "02:00:00:00:00:01" || p.Also[2].MAC != "" || p.Also[1].MTU != 1500 || len(p.Also) != 2 {
		t.Errorf("%+v", p.Also)
	}
}

func TestProcessesAndSoftware(t *testing.T) {
	ps := readProcesses([]Row{
		row(hrRun, "1", map[int]any{2: "systemd", 4: "/sbin/init", 7: 2}),
		row(hrRun, "9", map[int]any{7: 1}),
	})
	if len(ps) != 1 || ps[0].PID != 1 || ps[0].CPU != nil || ps[0].Memory != nil || ps[0].Running {
		t.Errorf("%+v", ps)
	}
	perf := row(hrRun, "2", map[int]any{2: "nginx", 7: 1})
	perf.Cells[hrPerf+"1"], perf.Cells[hrPerf+"2"] = cell(150), cell(2048)
	if p := readProcesses([]Row{perf})[0]; *p.CPU != 1500*time.Millisecond || *p.Memory != 2048*1024 || !p.Running {
		t.Errorf("%+v", p)
	}

	sw := readSoftware([]Row{
		row(hrInstalled, "1", map[int]any{2: "bash", 5: []byte{7, 232, 4, 25, 14, 12, 7, 0, '-', 2, 30}}),
		row(hrInstalled, "2", map[int]any{2: "odd", 5: []byte{0, 0, 1, 1, 0, 0, 0, 0}}),
	})
	if want := time.Date(2024, 4, 25, 16, 42, 7, 0, time.UTC); len(sw) != 2 || !sw[0].Installed.Equal(want) || !sw[1].Installed.IsZero() {
		t.Errorf("%+v", sw)
	}
}

func TestMaskBits(t *testing.T) {
	for mask, want := range map[string]int{"255.255.255.0": 24, "255.255.255.255": 32, "0.0.0.0": 0, "255.255.252.0": 22, "255.0.255.0": -1, "": -1} {
		if got := maskBits(mask); got != want {
			t.Errorf("%q is %d, want %d", mask, got, want)
		}
	}
}
