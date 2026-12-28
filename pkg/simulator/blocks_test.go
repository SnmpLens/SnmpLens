package simulator

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

const stackModel = `{
  "kind": "snmplens-simulator-model", "formatVersion": 2, "id": "stack", "name": "Stack", "category": "network",
  "system": { "descr": "stack", "objectId": "1.3.6.1.4.1.32473.1.3", "services": 2 },
  "parameters": [
    { "id": "members", "name": "Members", "min": 1, "max": 3, "default": 2 },
    { "id": "ports", "name": "Ports of each", "per": "members", "min": 2, "max": 8, "default": 4 }
  ],
  "controls": [
    { "id": "member", "name": "Member {#}", "each": "members", "states": { "ready": 1, "lost": 2 }, "bad": ["lost"] },
    { "id": "port", "name": "Port {#members}/{##}", "each": "ports", "states": { "up": 1, "empty": 2, "shut": 3 },
      "start": ["up", "up", "empty"], "off": ["empty", "shut"] },
    { "id": "load", "name": "Load {#members}/{##}", "each": "ports", "level": { "min": 0, "max": 100, "start": 10, "unit": "%" } }
  ],
  "computed": [
    { "id": "busy", "name": "Traffic of member {#}", "each": "members", "formula": "sum(if(is(port, up), load, 0))" }
  ],
  "interfaces": [
    { "index": "{100*#members+##}", "each": "ports", "descr": "Port {#members}/{##}", "name": "p{#members}/{##}", "speedMbps": 1000,
      "up": "is(port, up) * is(member, ready)", "adminDown": "is(port, shut)",
      "inOctetsPerSec": "load * 1000", "outOctetsPerSec": "load * draw(500, 600)", "vlan": [10, 20] },
    { "index": 900, "descr": "Uplink", "name": "up1", "speedMbps": 10000, "up": true, "trunk": true, "cage": true, "fibre": true },
    { "index": 999, "descr": "Management", "name": "me0", "up": true, "routed": true }
  ],
  "network": { "interface": 999 },
  "switching": { "vlans": [{ "id": 1, "name": "default" }, { "id": 10, "name": "users" }, { "id": 20, "name": "voice" }],
    "uplink": "up1", "stations": 2, "uplinkStations": 6, "mib": "q-bridge" },
  "neighbours": [{ "on": "p1/2", "name": "ap-1", "descr": "an access point", "port": "eth0", "kind": ["accessPoint", "switch"] }],
  "hardware": [
    { "index": 1, "class": "stack", "descr": "Stack" },
    { "index": "{100*#}", "each": "members", "in": 1, "position": "{#}", "class": "chassis", "name": "Switch {#}", "replaceable": true },
    { "index": "{100*#members+##}", "each": "ports", "in": "{100*#members}", "position": "{##}", "class": "port", "name": "p{#members}/{##}",
      "interface": "{100*#members+##}" }
  ],
  "objects": [
    { "oid": "1.3.6.1.4.1.32473.8.1.{#members}.{##}", "each": "ports", "type": "Integer32", "formula": "port" },
    { "oid": "1.3.6.1.4.1.32473.8.2.{#}", "each": "members", "type": "Gauge32", "formula": "busy" },
    { "oid": "1.3.6.1.4.1.32473.8.3.{#}", "each": "members", "type": "Integer32", "formula": "member" }
  ],
  "breakdowns": [
    { "id": "member-lost", "name": "A member is lost", "choose": "members", "steps": [{ "set": { "member": "lost" } }] },
    { "id": "all-out", "name": "Every cable of a member is pulled", "choose": "members", "steps": [{ "set": { "port": "empty" } }] },
    { "id": "port-short", "name": "A port takes its member with it", "choose": "ports", "steps": [{ "set": { "member": "lost", "port": "shut" } }] }
  ]
}`

func useStack(t *testing.T) Device {
	t.Helper()
	m, err := ParseCustomModel([]byte(stackModel))
	if err != nil {
		t.Fatal(err)
	}
	useCustomModels(t, m)
	return newBenchDevice(t, "57ac000000000001", "sw-stack", m.ID(), "127.0.0.9")
}

// A parameter that goes by another gives each of those its rows, whose numbers are
// written as the maker numbers them.
func TestPortsOfEachMemberAreNumberedByIt(t *testing.T) {
	d := useStack(t)
	d.Params = map[string]int{"members": 3, "ports": 5}
	tr := viewOf(t, d, "")
	names := under(tr, "1.3.6.1.2.1.31.1.1.1.1")
	if len(names) != 17 || names["101"] != "p1/1" || names["305"] != "p3/5" || names["900"] != "up1" {
		t.Errorf("the interfaces are %v", names)
	}
	if got := under(tr, "1.3.6.1.4.1.32473.8.1"); len(got) != 15 || got["1.3"] != 2 || got["2.1"] != 2 {
		// The starts go round over all of them: the sixth is member 2's first.
		t.Errorf("the ports are %v", got)
	}
	parts := under(tr, "1.3.6.1.2.1.47.1.1.1.1.4")
	if len(parts) != 1+3+15 || parts["300"] != 1 || parts["305"] != 300 {
		t.Errorf("the hardware is in %v", parts)
	}
	if at := NumberAt("ge-{#members-1}/0/{##-1}", Spot{Row: 7, Of: 2, Place: 3}); at != "1/2" {
		t.Errorf("a port is numbered %q", at)
	}
	if at := NumberAt("Eth1/{#+48}, to spine {#}", Spot{Row: 2}); at != "50" {
		t.Errorf("the second spine is on port %s", at)
	}
	if at := NameAt("Slot {#-1} of {#members}", Spot{Row: 7}); at != "Slot 6 of {#members}" {
		t.Errorf("a name is %q", at)
	}
	if at := NameAt("Port {#members}/{##} of {#}", Spot{Row: 7, Of: 2, Place: 3}); at != "Port 2/3 of 7" {
		t.Errorf("a name about a row is %q", at)
	}
}

// What the file says of its switching is in every MIB that says any of it.
func TestAFilesSwitchIsOne(t *testing.T) {
	d := useStack(t)
	tr := viewOf(t, d, "")
	base := under(tr, "1.3.6.1.2.1.17.1.4.1.2")
	if len(base) != 9 || base["1"] != 101 || base["9"] != 900 {
		t.Errorf("the bridge's ports are %v", base)
	}
	if got := under(tr, "1.3.6.1.2.1.17.7.1.4.3.1.1"); got["20"] != "voice" {
		t.Errorf("the VLANs are %v", got)
	}
	// An empty port has learnt nobody; the others have, and the uplink the rest.
	learnt := map[int]int{}
	for _, port := range under(tr, "1.3.6.1.2.1.17.4.3.1.2") {
		learnt[port.(int)]++
	}
	if learnt[3] != 0 || learnt[1] == 0 || learnt[9] < 6 {
		t.Errorf("learnt by port: %v", learnt)
	}
	heard := lldpHeard(tr)
	if len(heard) != 2 {
		t.Errorf("it hears %v", heard)
	}
}

// A neighbour the file names gives no address: CDP says it has none, and the port
// by its name when that is all there is.
func TestAFilesNeighbourIsHeardByCDPToo(t *testing.T) {
	m, err := ParseCustomModel([]byte(strings.NewReplacer(`{ "interface": 999 }`, `{ "interface": 999, "cdp": true }`,
		`"port": "eth0"`, `"port": "eth0", "platform": "AP-9"`).Replace(stackModel)))
	if err != nil {
		t.Fatal(err)
	}
	useCustomModels(t, m)
	tr := viewOf(t, newBenchDevice(t, "57ac000000000001", "sw-stack", m.ID(), "127.0.0.9"), "")
	const cache = "1.3.6.1.4.1.9.9.23.1.2.1.1."
	for column, want := range map[string]any{"4": []byte{}, "6": "ap-1", "7": "eth0", "8": "AP-9"} {
		if got := under(tr, cache+column)["102.1"]; !reflect.DeepEqual(got, want) {
			t.Errorf("column %s says %#v, not %#v", column, got, want)
		}
	}
}

// startStack runs the stack, with something listening to what it sends.
func startStack(t *testing.T, d Device) (*Fleet, *gosnmp.GoSNMP) {
	t.Helper()
	f := NewFleet()
	t.Cleanup(f.StopAll)
	d.WriteCommunity = "private"
	d = startOnFreePort(t, f, d)
	return f, connect(t, &gosnmp.GoSNMP{Target: d.Address, Port: uint16(d.Port), Version: gosnmp.Version2c, Community: d.Community, Timeout: 2 * time.Second, MaxOids: 60})
}

// A port put down is down in everything the device answers, its counters stay
// where they were, and it is said and sent.
func TestAPortGoesDownWhileTheDeviceRuns(t *testing.T) {
	d := useStack(t)
	f, g := startStack(t, d)
	const oper, in, change = ".1.3.6.1.2.1.2.2.1.8.101", ".1.3.6.1.2.1.31.1.1.1.6.101", ".1.3.6.1.2.1.2.2.1.9.101"
	read := func() (state int, octets uint64, at uint32) {
		t.Helper()
		res, err := g.Get([]string{oper, in, change})
		if err != nil {
			t.Fatal(err)
		}
		return res.Variables[0].Value.(int), res.Variables[1].Value.(uint64), res.Variables[2].Value.(uint32)
	}
	state, first, _ := read()
	if state != 1 {
		t.Fatalf("the port starts %d", state)
	}
	time.Sleep(30 * time.Millisecond)
	if err := f.SetControl(d.ID, "port.1", 2); err != nil {
		t.Fatal(err)
	}
	state, down, at := read()
	if state != 2 || down < first || down > first+100_000 || at == 0 {
		t.Fatalf("down, the port is %d, counted %d after %d and changed at %d", state, down, first, at)
	}
	time.Sleep(30 * time.Millisecond)
	if _, still, _ := read(); still != down {
		t.Errorf("a port that is down counts: %d then %d", down, still)
	}
	if err := f.SetControl(d.ID, "port.1", 1); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if state, up, _ := read(); state != 1 || up <= down || up > down+100_000 {
		t.Errorf("up again, the port is %d and counted %d after %d", state, up, down)
	}
	p, err := f.Page(d)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, c := range p.Changes {
		lines = append(lines, strings.TrimSpace(c.Object+c.Name+" "+c.To))
	}
	for _, want := range []string{"ifOperStatus.101 down(2)", "linkDown", "ifOperStatus.101 up(1)", "linkUp"} {
		if !slices.Contains(lines, want) {
			t.Errorf("%q is not among what changed: %v", want, lines)
		}
	}
	if p.Changed {
		t.Error("back as it was, the device is said changed")
	}
}

// A member that goes takes its ports with it, said in one line, and gives them
// back as they were.
func TestAMemberTakesItsPorts(t *testing.T) {
	d := useStack(t)
	f, g := startStack(t, d)
	if err := f.BreakDown(d.ID, "member-lost", 2); err != nil {
		t.Fatal(err)
	}
	up := func() []string {
		t.Helper()
		var out []string
		if err := g.BulkWalk(".1.3.6.1.2.1.2.2.1.8", func(p gosnmp.SnmpPDU) error {
			if p.Value == 1 {
				out = append(out, p.Name[strings.LastIndex(p.Name, ".")+1:])
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := fmt.Sprint(up()); got != "[101 102 104 900 999]" {
		t.Errorf("without its second member, what is up is %s", got)
	}
	p, err := f.Page(d)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(p.Changes, func(c Change) bool { return strings.HasPrefix(c.Object, "ifOperStatus") })
	if i < 0 || p.Changes[i].Others != 2 {
		t.Errorf("what is said of its ports: %+v", p.Changes)
	}
	if err := f.Mend(d.ID, "member-lost", 2); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(up()); got != "[101 102 104 201 203 204 900 999]" {
		t.Errorf("with it again, what is up is %s", got)
	}
}

// What a manager writes to a port shuts it, and what it writes elsewhere stays
// when the device's tables are made again.
func TestAManagerShutsAPort(t *testing.T) {
	d := useStack(t)
	f, g := startStack(t, d)
	g.Community = "private"
	const alias = ".1.3.6.1.2.1.31.1.1.1.18.101"
	set := func(name string, typ gosnmp.Asn1BER, v any) gosnmp.SNMPError {
		t.Helper()
		res, err := g.Set([]gosnmp.SnmpPDU{{Name: name, Type: typ, Value: v}})
		if err != nil {
			t.Fatal(err)
		}
		return res.Error
	}
	if e := set(alias, gosnmp.OctetString, "the printer"); e != gosnmp.NoError {
		t.Fatalf("the alias: %v", e)
	}
	if e := set(".1.3.6.1.2.1.2.2.1.7.101", gosnmp.Integer, 2); e != gosnmp.NoError {
		t.Fatalf("shutting it: %v", e)
	}
	if e := set(".1.3.6.1.2.1.2.2.1.7.101", gosnmp.Integer, 9); e != gosnmp.WrongValue {
		t.Errorf("9 is taken for a state of a port: %v", e)
	}
	res, err := g.Get([]string{".1.3.6.1.2.1.2.2.1.7.101", ".1.3.6.1.2.1.2.2.1.8.101", ".1.3.6.1.4.1.32473.8.1.1.1", alias})
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%v %v %v %s", res.Variables[0].Value, res.Variables[1].Value, res.Variables[2].Value, res.Variables[3].Value); got != "2 2 3 the printer" {
		t.Errorf("shut, the port reads %s", got)
	}
	if set, err := f.Settings(d.ID); err != nil || set["port.1"] != 3 {
		t.Errorf("the page has it at %v, %v", set, err)
	}
	set(".1.3.6.1.2.1.2.2.1.7.101", gosnmp.Integer, 1)
	if set, _ := f.Settings(d.ID); len(set) != 0 {
		t.Errorf("opened again, the port is at %v", set)
	}
	// And the maker's own object of the port is the same setting.
	set(".1.3.6.1.4.1.32473.8.1.1.1", gosnmp.Integer, 2)
	if set, _ := f.Settings(d.ID); set["port.1"] != 2 {
		t.Errorf("by its own object, the port is at %v", set)
	}
}

// A cable plugged into an empty port puts it up, and one with a port down at an
// end has nothing go through it.
func TestACableAndThePortsAtItsEnds(t *testing.T) {
	b := newTestBench(t)
	d := useStack(t)
	links := append(slices.Clone(b.links), Link{ID: "l9", A: LinkEnd{d.ID, "p1/3"}, B: LinkEnd{b.core.ID, "Te1/1/3"}})
	devices := func() []Device { return append(b.devices(), d) }
	if err := CheckLinks(devices(), links); err != nil {
		t.Fatal(err)
	}
	plan := func() (stack, core *tree) {
		w := PlanBench(devices(), links)
		s, c := d, b.core
		s.Wiring, c.Wiring = w[d.ID], w[b.core.ID]
		return viewOf(t, s, ""), viewOf(t, c, "")
	}
	stack, core := plan()
	if got := under(stack, "1.3.6.1.2.1.2.2.1.8")["103"]; got != 1 {
		t.Errorf("cabled, the empty port is %v", got)
	}
	heard := func(tr *tree) (out []string) {
		for _, h := range lldpHeard(tr) {
			out = append(out, h.name)
		}
		slices.Sort(out)
		return out
	}
	if !slices.Contains(heard(core), "sw-stack") || !slices.Contains(heard(stack), "core-01") {
		t.Errorf("the core hears %v and the stack %v", heard(core), heard(stack))
	}
	oper := fmt.Sprint(c9300Uplink(3))
	d.Controls = map[string]float64{"port.3": 3}
	stack, core = plan()
	if a, z := under(stack, "1.3.6.1.2.1.2.2.1.8")["103"], under(core, "1.3.6.1.2.1.2.2.1.8")[oper]; a != 2 || z != 2 {
		t.Errorf("shut at one end, the cable's ports are %v and %v", a, z)
	}
	if slices.Contains(heard(core), "sw-stack") || slices.Contains(heard(stack), "core-01") {
		t.Errorf("through a port that is shut, the core hears %v and the stack %v", heard(core), heard(stack))
	}
}

func TestBlocksRefuseWhatNoDeviceHas(t *testing.T) {
	for from, c := range map[string]struct{ to, want string }{
		`"vlan": [10, 20]`:          {`"vlan": [10, 30]`, "VLAN 30"},
		`"uplink": "up1"`:           {`"uplink": "up7"`, "uplink"},
		`"mib": "q-bridge"`:         {`"mib": "nortel"`, "nortel"},
		`"on": "p1/2"`:              {`"on": "p9/9"`, "p9/9"},
		`["accessPoint", "switch"]`: {`["toaster"]`, "toaster"},
		`"class": "chassis"`:        {`"class": "box"`, "box"},
		`"index": "{100*#members+##}", "each": "ports", "descr"`: {`"index": "{100*#members}", "each": "ports", "descr"`, "given twice"},
		`"per": "members"`:                         {`"per": "disks"`, "disks"},
		`"interface": 999`:                         {`"interface": 998`, "998"},
		`"up": "is(port, up) * is(member, ready)"`: {`"up": "is(prot, up)"`, "prot"},
		`"formatVersion": 2`:                       {`"formatVersion": 1`, "formatVersion"},
	} {
		if strings.Count(stackModel, from) == 0 {
			t.Fatalf("the model has no %s", from)
		}
		_, err := ParseCustomModel([]byte(strings.Replace(stackModel, from, c.to, 1)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.to, err)
		}
	}
}

// A step that names no row is about what goes with the row that was chosen: every
// port of a member, or the member of a port, and never those of the others.
func TestAStepIsAboutWhatGoesWithTheRowChosen(t *testing.T) {
	d := useStack(t)
	f, _ := startStack(t, d)
	set := func(id string, row int) map[string]float64 {
		t.Helper()
		if err := f.BreakDown(d.ID, id, row); err != nil {
			t.Fatal(err)
		}
		now := f.Now(d.ID)
		if err := f.Mend(d.ID, id, row); err != nil {
			t.Fatal(err)
		}
		return now
	}
	if now := set("all-out", 2); now["port.5"] != 2 || now["port.8"] != 2 || now["port.1"] != 0 || now["port.4"] != 0 {
		t.Errorf("the ports of member 2 are out: %v", now)
	}
	if now := set("port-short", 6); now["member.2"] != 2 || now["member.1"] != 0 || now["port.6"] != 3 || now["port.5"] == 3 {
		t.Errorf("port 2/2 took its member with it: %v", now)
	}
}
