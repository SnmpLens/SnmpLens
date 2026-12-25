package app

import (
	"strings"
	"testing"

	"SnmpLens/pkg/topology"
)

// The devices of a simulated network are found on its sites, from what each says of
// where it is, and a printer and a UPS are told from the other hosts.
func TestTheSitesOfASimulatedNetwork(t *testing.T) {
	c := newCampus(t, SimulatedNetworkSpec{Devices: 60, Sites: 3}, append([]string{"hp-laserjet", "apc-smart-ups", "linux-server", "cisco-isr-4331"}, switches...)...)
	kinds := map[string]string{}
	for i, s := range c.seen {
		if s.Location == "" {
			t.Errorf("%s says nothing of where it is", s.Name)
		}
		kinds[c.at[i]] = s.Kind
	}
	for word, kind := range map[string]string{"printer": "printer", "ups": "ups", "srv": "host"} {
		found := 0
		for id, name := range c.name {
			if strings.Contains(name, "-"+word+"-") && kinds[id] != "" {
				if found++; kinds[id] != kind {
					t.Errorf("%s is a %s", name, kinds[id])
				}
			}
		}
		if found == 0 {
			t.Errorf("no %s", word)
		}
	}
	sites, how := topology.Sites(&c.graph, nil)
	if len(sites) != 3 {
		t.Fatalf("%d sites: %+v", len(sites), sites)
	}
	for _, site := range sites {
		for _, id := range site.Nodes {
			if name := c.name[id]; name != "" && kinds[id] != "" && !strings.HasPrefix(name, strings.ToLower(site.Name)+"-") {
				t.Errorf("%s is in %s: %+v", name, site.Name, how[id])
			}
		}
	}
}
