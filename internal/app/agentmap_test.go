package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/topology"
)

// The map an agent is given is the window's, over the devices it was granted, with
// what each layer says; the others are only what a neighbour names.
func TestTheAgentsMapOfASimulatedNetwork(t *testing.T) {
	c := newCampus(t, SimulatedNetworkSpec{Devices: 160, Sites: 4, VPN: true}, append([]string{"cisco-isr-4331", "fortigate-60f", "linux-server"}, switches...)...)
	a := c.life.a
	if err := a.allowAgent(true); err != nil {
		t.Fatal(err)
	}
	if err := a.grantAgent(c.devices, true); err != nil {
		t.Fatal(err)
	}
	r := NewAgentReaders(a.dataDir).Now()
	r.a.secrets = readOnlySecrets{a.secrets} // the bench keeps them in a directory of their own
	ask := []string{layers.VPN, layers.Links, layers.Vlans, layers.Tree, layers.Routes, layers.Served}
	m, err := r.Map(context.Background(), nil, ask, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Asked) != len(c.devices) || len(m.Unread) > 0 {
		t.Errorf("%d of %d devices asked, unread: %v", len(m.Asked), len(c.devices), m.Unread)
	}
	var cables, tunnels, sessions, vlans, closed int
	for i := range m.Links {
		l := &m.Links[i]
		switch {
		case l.Tunnel != nil:
			tunnels++
		case l.Session != nil:
			sessions++
		}
		if l.Cable != nil && l.Cable.Mbps > 0 {
			cables++
		}
		if l.VLANs != nil {
			vlans++
		}
		if l.Branch != nil && (l.Branch.ClosedAtA || l.Branch.ClosedAtB) {
			closed++
		}
	}
	if cables == 0 || tunnels == 0 || sessions == 0 || vlans == 0 || closed == 0 {
		t.Errorf("links: %d with a speed, %d tunnels, %d sessions, %d with VLANs, %d closed", cables, tunnels, sessions, vlans, closed)
	}
	if len(m.VLANs) == 0 || len(m.Trees) == 0 || len(m.Services) == 0 || len(m.Networks) == 0 || len(m.Sites) != 4 {
		t.Errorf("%d VLANs, %d trees, %d services, %d networks, %d sites", len(m.VLANs), len(m.Trees), len(m.Services), len(m.Networks), len(m.Sites))
	}
	if len(m.Weak) == 0 || m.Weak[0].Cut == 0 {
		t.Errorf("weak points: %+v", m.Weak)
	}
	if len(m.Places) == 0 {
		t.Error("no device says where it is")
	}

	// What was just read answers for a part of it, drawn without the rest.
	fewer, err := r.Map(context.Background(), nil, []string{layers.Links}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !fewer.Read.Equal(m.Read) || len(fewer.VLANs) > 0 || slices.ContainsFunc(fewer.Links, func(l topology.Link) bool { return l.Tunnel != nil }) {
		t.Errorf("the cables alone, read at %v and not %v: %d VLANs", fewer.Read, m.Read, len(fewer.VLANs))
	}
	// A site is what the devices say it is, on the map as in the list.
	for _, site := range m.Sites {
		in, err := r.InSite(context.Background(), strings.ToUpper(site.Name))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range in {
			if id, _ := m.Node(d.Address); !slices.Contains(site.Nodes, id) {
				t.Errorf("%s is in %s for the list alone", d.Address, site.Name)
			}
		}
		if len(in) == 0 {
			t.Errorf("nothing is in %s", site.Name)
		}
	}
	health, err := r.Health(context.Background(), c.devices, false)
	if err != nil || len(health) != len(c.devices) {
		t.Fatalf("what %d of %d devices run on: %v", len(health), len(c.devices), err)
	}
	disks := 0
	for _, h := range health {
		if h.Hardware != nil {
			disks += len(h.Hardware.Disks)
		}
	}
	if disks == 0 {
		t.Error("no server has a disk")
	}
	if _, err := r.Health(context.Background(), []string{"203.0.113.1"}, false); !errors.Is(err, ErrNotGranted) {
		t.Errorf("of a device not granted: %v", err)
	}

	// The way from a site to another is through the tunnels, and inside one needs none.
	named := func(kind string, of func(string) bool) topology.Node {
		i := slices.IndexFunc(m.Nodes, func(n topology.Node) bool { return n.Kind == kind && m.Asked[n.ID].Address != "" && of(n.Name) })
		if i < 0 {
			t.Fatalf("no %s to go from or to", kind)
		}
		return m.Nodes[i]
	}
	from := named("router", func(string) bool { return true })
	site, _, _ := strings.Cut(from.Name, "-")
	here := func(name string) bool { return strings.HasPrefix(name, site+"-") }
	for _, w := range []struct {
		to        string
		tunnelled bool
		ends      []routes.End
	}{
		{named("switch", here).Name, false, []routes.End{routes.Arrives}},
		{named("router", func(name string) bool { return !here(name) }).Name, true, []routes.End{routes.Arrives}},
	} {
		path, at, err := r.Path(context.Background(), m.Asked[from.ID].Address, w.to, w.tunnelled)
		if err != nil {
			t.Fatal(err)
		}
		var ends []routes.End
		for _, h := range path.Ends() {
			ends = append(ends, h.Ways[0].End)
		}
		if !slices.Equal(ends, w.ends) || at.Asked[path.From].Address != m.Asked[from.ID].Address {
			t.Errorf("from %s to %s, tunnels %v: %v, %+v", from.Name, w.to, w.tunnelled, ends, path)
		}
	}

	if _, err := r.Map(context.Background(), nil, []string{"plugged"}, false); err == nil || !strings.Contains(err.Error(), "links, vlans") {
		t.Errorf("a layer there is not: %v", err)
	}
	rates, err := c.life.ratesOf(context.Background(), c.seen, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	counted := 0
	for _, of := range rates {
		counted += len(of)
	}
	if counted == 0 {
		t.Errorf("no port was counted: %v", rates)
	}

	// Granted one device alone, the others are its neighbours and are asked nothing.
	core := c.devices[slices.IndexFunc(c.seen, func(s topology.Sighting) bool { return s.Kind == "switch" && len(s.Neighbours) > 2 })]
	if err := a.grantAgent(slices.DeleteFunc(slices.Clone(c.devices), func(d string) bool { return d == core }), false); err != nil {
		t.Fatal(err)
	}
	if m, err = r.Map(context.Background(), nil, []string{layers.Links}, true); err != nil {
		t.Fatal(err)
	}
	if len(m.Asked) != 1 || len(m.Nodes) < 3 {
		t.Errorf("%d asked of %d", len(m.Asked), len(m.Nodes))
	}
	for i := range m.Nodes {
		if id := m.Nodes[i].ID; m.Asked[id].Address == "" && m.Unread[id] != "" {
			t.Errorf("a neighbour not granted was asked: %q", m.Unread[id])
		}
	}
	if _, _, err := r.Path(context.Background(), c.devices[len(c.devices)-1], "10.0.0.1", false); err == nil && c.devices[len(c.devices)-1] != core {
		t.Error("a path from a device that is not granted")
	}
}

// The document is read once for all the targets: read for each of them, two thousand
// took five seconds, at every question of the agent's.
func TestManyTargetsAreReadAtOnce(t *testing.T) {
	const many = 2000
	var list strings.Builder
	overrides := map[string]any{}
	for i := range many {
		a := fmt.Sprintf("10.0.%d.%d", i/250, i%250+1)
		fmt.Fprintln(&list, a)
		overrides[a] = map[string]any{"community": "c" + a, "snmpVersion": "v1"}
	}
	a := &App{dataDir: t.TempDir()}
	body, _ := json.Marshal(map[string]any{"targets": list.String(), "targetOverrides": overrides})
	if err := a.StateSave("settings", string(body)); err != nil {
		t.Fatal(err)
	}
	if err := a.allowAgent(true); err != nil {
		t.Fatal(err)
	}
	granted := make([]string, 0, many)
	for address := range overrides {
		granted = append(granted, address)
	}
	if err := a.grantAgent(granted, true); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	all, err := NewAgentReaders(a.dataDir).Now().Devices()
	if err != nil || len(all) != many || all[many-1].Version != "v1" {
		t.Fatalf("%d devices, %v", len(all), err)
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("%d targets took %v", many, took)
	}
}
