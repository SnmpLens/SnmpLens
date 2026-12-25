package app

import (
	"context"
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
	r := NewAgentReader(a.configDir)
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
