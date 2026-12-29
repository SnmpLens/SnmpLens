package simulator

import (
	"bytes"
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// edgeModel is a router with a line to its provider, a phone and the invented core on
// its ports, a BGP session, tunnels, and texts that are each device's own.
const edgeModel = `{
  "kind": "snmplens-simulator-model", "formatVersion": 2, "id": "edge", "name": "Edge", "category": "network",
  "system": { "descr": "edge", "objectId": "1.3.6.1.4.1.32473.1.4", "services": 78 },
  "parameters": [{ "id": "cpus", "name": "Processors", "min": 1, "max": 8, "default": 4 }],
  "controls": [
    { "id": "line", "name": "Line", "states": { "up": 1, "cut": 2 }, "bad": ["cut"], "notify": { "cut": "bgpBackwardTransition" } },
    { "id": "ssh", "name": "Session", "states": { "open": 1, "closed": 2 } },
    { "id": "far", "name": "Far tunnel", "states": { "up": 1, "down": 2 } }
  ],
  "interfaces": [
    { "index": 1, "descr": "wan", "name": "wan", "alias": "to {provider} from {line}", "up": "is(line, up)" },
    { "index": 2, "descr": "lan", "name": "lan", "alias": "LAN of {name}", "up": true, "combo": true },
    { "index": 3, "descr": "guests", "name": "guests", "up": true, "behind": 1 },
    { "index": 4, "descr": "spare", "name": "spare", "up": "is(far, down)" },
    { "index": 9, "descr": "Null0", "name": "Nu0", "type": 1, "up": true }
  ],
  "network": {
    "interface": 2, "host": 1, "machines": 3, "router": true, "ttl": 255, "tcp": [22, { "port": 443, "while": "is(line, up)" }], "cdp": true,
    "addresses": [
      { "interface": 1, "address": "203.0.113.2/30", "provider": true },
      { "interface": 3, "vlan": 30, "machines": 2 }
    ],
    "routes": [{ "to": "10.99.0.0/16", "via": 254 }],
    "connections": [
      { "port": 22, "peer": 50, "peerPort": 50022, "while": "is(ssh, open)" },
      { "port": 443, "peer": "198.51.100.77", "peerPort": 40443 }
    ]
  },
  "neighbours": [
    { "on": "lan", "name": "core-sw-01", "port": "Gi1/0/1", "kind": ["switch", "router"], "address": 2 },
    { "on": "guests", "name": "ap-9", "port": "eth0", "kind": ["accessPoint"], "address": 9 }
  ],
  "bgp": { "as": 65010, "id": "10.255.0.1", "peers": [
    { "provider": true, "as": 64500, "up": "is(line, up)", "routes": ["192.0.2.0/24"] },
    { "address": "198.51.100.9", "as": 64501, "up": false, "routes": ["198.18.0.0/15"] }
  ] },
  "tunnels": { "mib": "cisco", "while": "is(line, up)", "list": [
    { "name": "to-hq", "peer": "198.51.100.34", "up": true, "hours": 5, "encryption": 6, "group": 6, "networks": [{ "remote": "10.7.0.0/16", "inOctetsPerSec": 1000 }] },
    { "name": "to-store", "peer": "192.0.2.144", "up": "is(far, up)", "hours": 1, "encryption": 4, "group": 1, "networks": [{ "local": "10.99.0.0/16", "remote": "10.12.0.0/24" }] }
  ] },
  "host": { "memoryKB": 1000000, "running": "40 + cpus", "storage": [{ "index": 1, "descr": "disk", "kind": "fixedDisk", "size": "1000 * cpus", "used": 10 }] },
  "ucd": { "memoryKB": 1000000, "swapKB": 0, "processors": "cpus", "user": 1, "system": 1, "load": 0.1 },
  "objects": [
    { "oid": "1.3.6.1.4.1.32473.4.1.0", "type": "OctetString", "value": "I am {name} at {address}" },
    { "oid": "1.3.6.1.4.1.32473.4.2.0", "type": "OctetString", "value": "{serial SN9999??}" },
    { "oid": "1.3.6.1.4.1.32473.4.3.0", "type": "OctetString", "value": "again {serial SN9999??}" },
    { "oid": "1.3.6.1.4.1.32473.4.4.0", "type": "OctetString", "macOf": 2 },
    { "oid": "1.3.6.1.4.1.32473.4.5.0", "type": "OctetString", "macOf": "ap-9" }
  ],
  "notifications": [
    { "name": "bgpBackwardTransition", "oid": "1.3.6.1.2.1.15.7.2", "objects": ["1.3.6.1.2.1.15.3.1.2.{provider}"] },
    { "name": "edgeAlarm", "oid": "1.3.6.1.4.1.32473.4.0.1", "objects": [{ "oid": "1.3.6.1.4.1.32473.4.9.0", "number": 7 }] }
  ]
}`

func useEdge(t *testing.T, id string) Device {
	t.Helper()
	m, err := ParseCustomModel([]byte(edgeModel))
	if err != nil {
		t.Fatal(err)
	}
	useCustomModels(t, m)
	return newBenchDevice(t, id, "edge-"+id[len(id)-1:], m.ID(), "127.0.0.9")
}

// What is a device's own is in its texts: its name, its addresses, its serial number,
// which is the same wherever it says it, and nobody else's.
func TestATextSaysWhatIsTheDevicesOwn(t *testing.T) {
	const own = "1.3.6.1.4.1.32473.4."
	d := useEdge(t, "ed6e000000000001")
	tr := viewOf(t, d, "")
	text := func(tr *tree, oid string) string { return textOf(readAt(tr, oid, clock{})) }

	var address string
	for a, index := range under(tr, "1.3.6.1.2.1.4.20.1.2") {
		if asInt(index) == 2 {
			address = a
		}
	}
	if a, err := netip.ParseAddr(address); err != nil || a.As4()[3] != 1 {
		t.Errorf("its address is %q, not the first of its network", address)
	}
	if got, want := text(tr, own+"1.0"), "I am edge-1 at "+address; got != want {
		t.Errorf("it says %q, not %q", got, want)
	}
	serial := text(tr, own+"2.0")
	if !regexp.MustCompile(`^SN[0-9]{4}[0-9B-Z]{2}$`).MatchString(serial) || text(tr, own+"3.0") != "again "+serial {
		t.Errorf("its serial number is %q, then %q", serial, text(tr, own+"3.0"))
	}
	if other := text(viewOf(t, useEdge(t, "ed6e000000000002"), ""), own+"2.0"); other == serial {
		t.Errorf("two devices have the serial number %s", serial)
	}

	alias := under(tr, "1.3.6.1.2.1.31.1.1.1.18")
	if got := textOf(alias["2"]); got != "LAN of edge-1" {
		t.Errorf("the port is called %q", got)
	}
	if got := textOf(alias["1"]); got != "to 203.0.113.1 from 203.0.113.2" {
		t.Errorf("the line is called %q", got)
	}

	macs := under(tr, "1.3.6.1.2.1.2.2.1.6")
	if got := bytesOf(readAt(tr, own+"4.0", clock{})); len(got) != 6 || !bytes.Equal(got, bytesOf(macs["2"])) {
		t.Errorf("macOf is %x, the port's %x", got, macs["2"])
	}
	chassis := under(tr, "1.0.8802.1.1.2.1.4.1.1.5")
	if got := bytesOf(readAt(tr, own+"5.0", clock{})); len(got) != 6 ||
		!slices.ContainsFunc(slices.Collect(maps.Values(chassis)), func(v any) bool { return bytes.Equal(bytesOf(v), got) }) {
		t.Errorf("the neighbour's address is %x, and those heard are %x", got, chassis)
	}
	if got := bytesOf(macs["9"]); len(got) != 0 {
		t.Errorf("Null0 has the address %x", got)
	}
}

// A router's addresses, routes, sessions and connections are one thing said in every
// table, and what goes over a line goes with it.
func TestTheNetworkOfAFileIsOneInAllItsTables(t *testing.T) {
	d := useEdge(t, "ed6e000000000003")
	up := viewOf(t, d, "")
	d.Controls = map[string]float64{"line": 2, "ssh": 2}
	cut := viewOf(t, d, "")

	at := under(up, "1.3.6.1.2.1.4.20.1.2") // by address, the interface
	guests := addrIn(benchPrefix(0, 30), 1).Addr().String()
	if at["203.0.113.2"] == nil || at[guests] == nil || len(at) != 3 {
		t.Errorf("its addresses: %v", at)
	}

	routes := func(tr *tree) []string {
		return slices.Sorted(maps.Keys(under(tr, "1.3.6.1.2.1.4.24.4.1.5"))) // ipCidrRouteIfIndex
	}
	const (
		sent      = "192.0.2.0.255.255.255.0.0.203.0.113.1" // by the provider
		other     = "198.18.0.0.255.254.0.0.0.198.51.100.9" // by a peer that is not up
		byDefault = "0.0.0.0.0.0.0.0.0.203.0.113.1"
	)
	static := func(routes []string) bool {
		return slices.ContainsFunc(routes, func(r string) bool { return strings.HasPrefix(r, "10.99.0.0.255.255.0.0.0.") })
	}
	if got := routes(up); !slices.Contains(got, sent) || !slices.Contains(got, byDefault) || slices.Contains(got, other) || !static(got) {
		t.Errorf("its routes: %v", got)
	}
	if got := routes(cut); slices.Contains(got, sent) || !static(got) {
		t.Errorf("its routes with the line cut: %v", got)
	}

	peers := func(tr *tree) map[string]any { return under(tr, "1.3.6.1.2.1.15.3.1.2") }
	if got := peers(up); asInt(got["203.0.113.1"]) != 6 || asInt(got["198.51.100.9"]) == 6 || got["198.51.100.9"] == nil {
		t.Errorf("its peers: %v", got)
	}
	if got := peers(cut)["203.0.113.1"]; asInt(got) == 6 || got == nil {
		t.Errorf("the provider's session is %v with the line cut", got)
	}

	open := func(tr *tree, port string) (n int) {
		for inst, state := range under(tr, "1.3.6.1.2.1.6.13.1.1") {
			if strings.HasSuffix(inst, "."+port) && asInt(state) == 5 {
				n++
			}
		}
		return n
	}
	if open(up, "50022") != 1 || open(cut, "50022") != 0 {
		t.Errorf("the session: %d open, then %d", open(up, "50022"), open(cut, "50022"))
	}
	listens := func(tr *tree, port string) bool {
		return asInt(under(tr, "1.3.6.1.2.1.6.13.1.1")["0.0.0.0."+port+".0.0.0.0.0"]) == 2
	}
	if !listens(up, "22") || !listens(up, "443") || !listens(cut, "22") || listens(cut, "443") {
		t.Errorf("it listens on 443 with the line up: %v, and cut: %v", listens(up, "443"), listens(cut, "443"))
	}
}

// A connection that closes while the device runs is gone from its table, and said.
func TestAConnectionThatClosesIsSaid(t *testing.T) {
	d := useEdge(t, "ed6e000000000008")
	f, g := startStack(t, d)
	if err := f.SetControl(d.ID, "ssh", 2); err != nil {
		t.Fatal(err)
	}
	for inst := range said(t, g, ".1.3.6.1.2.1.6.13.1.1") {
		if strings.HasSuffix(inst, ".50022") {
			t.Errorf("%s is still there", inst)
		}
	}
	p, err := f.Page(d)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(p.Changes, func(c Change) bool {
		return c.Kind == ChangeGone && strings.HasPrefix(c.Object, "tcpConnState.") && strings.HasSuffix(c.Object, ".50022") && c.From == "established(5)"
	}) {
		t.Errorf("what changed: %+v", p.Changes)
	}
}

// Cisco's flow monitor lists the tunnels that are up, and none of them with the line cut.
func TestTheTunnelsOfAFile(t *testing.T) {
	d := useEdge(t, "ed6e000000000004")
	remote := func(d Device) (out []string) {
		for _, v := range under(viewOf(t, d, ""), "1.3.6.1.4.1.9.9.171.1.3.2.1.5") {
			out = append(out, netip.AddrFrom4([4]byte(bytesOf(v))).String())
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	if got := remote(d); !slices.Equal(got, []string{"192.0.2.144", "198.51.100.34"}) {
		t.Errorf("its tunnels: %v", got)
	}
	d.Controls = map[string]float64{"far": 2}
	if got := remote(d); !slices.Equal(got, []string{"198.51.100.34"}) {
		t.Errorf("its tunnels, one being down: %v", got)
	}
	d.Controls = map[string]float64{"line": 2}
	if got := remote(d); len(got) != 0 {
		t.Errorf("its tunnels, the line being cut: %v", got)
	}
}

// A size may go by a parameter, and a machine that lists no process says how many it has.
func TestASizeGoesByAParameter(t *testing.T) {
	d := useEdge(t, "ed6e000000000005")
	for _, n := range []int{4, 8} {
		d.Params = map[string]int{"cpus": n}
		tr := viewOf(t, d, "")
		if got := asInt(readAt(tr, "1.3.6.1.2.1.25.1.6.0", clock{})); got != 40+n {
			t.Errorf("%d processors: %d processes", n, got)
		}
		if got := asInt(readAt(tr, "1.3.6.1.2.1.25.2.3.1.5.1", clock{})) * asInt(readAt(tr, "1.3.6.1.2.1.25.2.3.1.4.1", clock{})); got != 1000*n*1024 {
			t.Errorf("%d processors: a disk of %d octets", n, got)
		}
		if got := len(under(tr, "1.3.6.1.2.1.25.3.3.1.2")); got != n && got != 0 {
			t.Errorf("%d processors: %d listed", n, got)
		}
	}
}

// A linkDown is about a port that is down, a linkUp about one that is up; an object of a
// notification may be a number of its own, and one of the provider's names its address.
func TestTheNotificationsOfAFileNameWhatTheyAreAbout(t *testing.T) {
	d := useEdge(t, "ed6e000000000006")
	m, _ := findModel(d.Model)
	said := map[string]Notification{}
	for _, n := range d.notifications(m) {
		said[n.Name] = n.alone()
	}
	for name, index := range map[string]string{"linkDown": "4", "linkUp": "1"} {
		n := said[name]
		if len(n.Objects) == 0 || !strings.HasSuffix(n.Objects[0], "."+index) {
			t.Errorf("%s is about %v, not the interface %s", name, n.Objects, index)
		}
	}
	if n := said["edgeAlarm"]; len(n.numbers) != 1 || n.numbers[0] == nil || *n.numbers[0] != 7 {
		t.Errorf("the alarm's number: %+v", n)
	}
	n := said["bgpBackwardTransition"].from(netip.MustParseAddr("203.0.113.1"))
	if !slices.Equal(n.Objects, []string{"1.3.6.1.2.1.15.3.1.2.203.0.113.1"}) {
		t.Errorf("the session's notification is about %v", n.Objects)
	}
}

// What a device bridges for is learnt with it where it is cabled, and a port beside a
// cage takes a cable of either kind.
func TestAFilesPortBridgesForWhatIsBehindIt(t *testing.T) {
	edge := useEdge(t, "ed6e000000000007")
	sw := newBenchDevice(t, "acce550000000009", "sw-1", "cisco-catalyst-24", "127.0.0.3")
	links := []Link{{ID: "l", A: LinkEnd{edge.ID, "lan"}, B: LinkEnd{sw.ID, "Fa0/3"}}}
	if err := CheckLinks([]Device{edge, sw}, links); err != nil {
		t.Fatal(err)
	}
	wiring := PlanBench([]Device{edge, sw}, links)
	sw.Wiring = wiring[sw.ID]
	learnt := 0
	for vlan := range sw.Wiring.Ports {
		learnt += len(sw.Wiring.Ports[vlan].Behind)
	}
	if learnt < 2 {
		t.Errorf("the switch has learnt %d stations through the cable: %+v", learnt, sw.Wiring)
	}
}

func TestTheNetworkOfAFileIsRefusedForWhatIsWrong(t *testing.T) {
	for from, c := range map[string]struct{ to, want string }{
		`"host": 1,`:                  {`"host": 1, "vlan": 10,`, "which address it has"},
		`"router": true,`:             {``, "router"},
		`"address": "203.0.113.2/30"`: {`"address": "203.0.113.2"`, "203.0.113.2"},
		`"to": "10.99.0.0/16"`:        {`"to": "10.99.0.1/16"`, "routes[0]"},
		`"vlan": 30`:                  {`"vlan": 5000`, "4094"},
		`{ "port": 443, "while"`:      {`{ "port": 22, "while"`, "given once"},
		`"while": "is(ssh, open)"`:    {`"while": "is(shh, open)"`, "shh"},
		`"peer": 50,`:                 {`"peer": 300,`, "1 to 254"},
		`"id": "10.255.0.1"`:          {`"id": "::1"`, "IPv4"},
		`"as": 64501`:                 {`"as": 70000`, "65535"},
		`"address": "198.51.100.9"`:   {`"address": "203.0.113.1"`, "given once"},
		`"mib": "cisco"`:              {`"mib": "juniper"`, "juniper"},
		`"remote": "10.12.0.0/24"`:    {`"remote": "10.12.0.9/24"`, "IPv4 networks"},
		`"macOf": 2`:                  {`"macOf": 9`, "macOf"},
		`"macOf": "ap-9"`:             {`"macOf": "ap-8"`, "ap-8"},
		`"behind": 1`:                 {`"behind": 900`, "behind"},
		`"size": "1000 * cpus"`:       {`"size": "1000 * line"`, "from the parameters alone"},
		`"running": "40 + cpus"`:      {`"running": -4`, "running"},
		`"formatVersion": 2`:          {`"formatVersion": 1`, "formatVersion"},
		`"number": 7`:                 {`"number": 7, "text": "seven"`, "number"},
	} {
		if strings.Count(edgeModel, from) == 0 {
			t.Fatalf("the model has no %s", from)
		}
		_, err := ParseCustomModel([]byte(strings.Replace(edgeModel, from, c.to, 1)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.to, err)
		}
	}
}

// asInt is a value read as the whole number it is, -1 for one that is none.
func asInt(v any) int {
	n := -1
	fmt.Sscan(fmt.Sprint(v), &n)
	return n
}

// Two connections of a server with the same machine drew the same port once in
// sixteen thousand devices, and such a device did not start: a socket is listed once.
func TestTwoConnectionsWithOneMachineHaveTwoPorts(t *testing.T) {
	m := modelOf(t, linuxServer)
	const database, of = 5432, "1.3.6.1.2.1.6.13.1.1."
	ports := func(seed uint64) []string {
		tr, err := newTree(m.build(Identity{Name: "srv", Seed: seed}))
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		var out []string
		for _, e := range tr.entries {
			if row, ok := strings.CutPrefix(strings.TrimPrefix(e.name, "."), of); ok && strings.Contains(row, fmt.Sprintf(".%d.", database)) && !strings.HasPrefix(row, "0.0.0.0.") {
				out = append(out, row)
			}
		}
		return out
	}
	met := 0
	for seed := uint64(0); met < 3; seed++ {
		if mix(seed+90001)%16000 != mix(seed+90002)%16000 {
			continue
		}
		met++
		if got := ports(seed); len(got) != 2 || got[0] == got[1] {
			t.Errorf("seed %d: the sessions with the database are %v", seed, got)
		}
	}
}
