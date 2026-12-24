package app

import "testing"

// The Network tab's requests are the renderer's: each device asked with its
// own identifiers, opened — a profile's, a target's own transport, or the
// defaults — the switch never among the gateways, the template the defaults
// and every target known, the depth within 0 to 3.
func TestTheNetworkRequestsAreTheRenderers(t *testing.T) {
	a := identifiersApp(t)

	disc, err := a.discoverRequest(" 10.0.0.0/30 ", "p-edge01", 5)
	if err != nil {
		t.Fatal(err)
	}
	if disc.CIDR != "10.0.0.0/30" || disc.Community != "edge-ro" || disc.Version != "v2c" || disc.Timeout != 5 || disc.Port != 161 {
		t.Errorf("discovery with a profile: %+v", disc)
	}
	if disc, _ = a.discoverRequest("10.0.0.0/30", "", 1); disc.Community != "s3cr3t" || disc.Timeout != 1 {
		t.Errorf("discovery on the defaults: %+v", disc)
	}

	creds, port, err := a.discoverCredentials("10.0.0.0/30", []string{"", "p-edge01", "p-gone"}, 1)
	if err != nil || port != 161 || len(creds) != 2 || creds[0].ID != "" || creds[0].Community != "s3cr3t" || creds[1].ID != "p-edge01" || creds[1].Community != "edge-ro" {
		t.Errorf("several identifiers: %+v on %d, %v", creds, port, err)
	}
	if _, _, err := a.discoverCredentials("10.0.0.0/30", []string{"p-gone"}, 1); err == nil {
		t.Error("a scan with nothing chosen is sent")
	}

	pm, err := a.portMapRequest("10.0.0.1", []string{"10.0.0.1", "", "10.0.0.2"}, true)
	if err != nil {
		t.Fatal(err)
	}
	sw := pm.Switch
	if len(sw.Targets) != 1 || sw.Targets[0] != "10.0.0.1" || sw.Version != "v3" || sw.V3.User != "ops" || sw.V3.AuthPass != "auth-pass-1" || sw.Port != 1161 {
		t.Errorf("the switch is asked with %+v", sw)
	}
	if len(pm.Gateways) != 1 || pm.Gateways[0].Community != "s3cr3t" || pm.Gateways[0].Timeout != 9 || !pm.ResolveNames {
		t.Errorf("the gateways are %+v", pm.Gateways)
	}

	topo, err := a.topologyRequest([]string{"10.0.0.2"}, 7)
	if err != nil {
		t.Fatal(err)
	}
	if topo.Depth != 3 || len(topo.Seeds) != 1 || topo.Seeds[0].Timeout != 9 || len(topo.Template.Targets) != 0 ||
		topo.Template.Community != "s3cr3t" || len(topo.Known) != 2 || topo.Known[0].V3.User != "ops" {
		t.Errorf("the topology is asked with %+v", topo)
	}
	if topo, _ = a.topologyRequest(nil, -1); topo.Depth != 0 || topo.Seeds == nil {
		t.Errorf("no seed, a negative depth: %+v", topo)
	}
}

// A sheet asks a target with its own identifiers, and a device that is none
// with the profile a discovery found it with, or the defaults.
func TestADevicesSheetAsksAsTheDeviceIsKnown(t *testing.T) {
	a := identifiersApp(t)
	for _, c := range []struct{ device, answeredTo, community, version string }{
		{"10.0.0.2", "p-edge01", "s3cr3t", "v2c"},
		{"10.0.0.7", "p-edge01", "edge-ro", "v2c"},
		{"10.0.0.7", "", "s3cr3t", "v2c"},
		{"10.0.0.7", "p-gone", "s3cr3t", "v2c"},
	} {
		req, err := a.deviceRequest(c.device, c.answeredTo)
		if err != nil || req.Community != c.community || req.Version != c.version || len(req.Targets) != 1 || req.Targets[0] != c.device {
			t.Errorf("%s found by %q: %+v, %v", c.device, c.answeredTo, req, err)
		}
	}
	if req, err := a.deviceRequest("10.0.0.1", "p-edge01"); err != nil || req.Version != "v3" || req.V3.User != "ops" || req.Port != 1161 {
		t.Errorf("a target with a profile: %+v, %v", req, err)
	}
}
