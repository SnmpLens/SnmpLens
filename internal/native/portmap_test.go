package native

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"SnmpLens/pkg/portmap"
)

// The table is portMap.js's, case for case: the rows each query keeps — a MAC
// however it is written — and the CSV, read from the table the renderer's
// test reads too.
func TestThePortMapReadsAsTheWebviewReadsIt(t *testing.T) {
	raw, err := os.ReadFile("testdata/portrows.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared struct {
		Map   portmap.Map
		Cases []struct {
			Query    string
			UsedOnly bool
			Rows     []string
		}
		CSV [][]string
	}
	if err := json.Unmarshal(raw, &shared); err != nil {
		t.Fatal(err)
	}
	for _, c := range shared.Cases {
		got := []string{}
		for _, r := range portRows(&shared.Map, c.Query, c.UsedOnly) {
			s := strconv.Itoa(r.port.IfIndex) + "/-"
			if r.station != nil {
				s = strconv.Itoa(r.port.IfIndex) + "/" + r.station.MAC
			}
			if r.first {
				s += "/first"
			}
			got = append(got, s)
		}
		if !slices.Equal(got, c.Rows) && !(len(got) == 0 && len(c.Rows) == 0) {
			t.Errorf("%q used only %v: %v, want %v", c.Query, c.UsedOnly, got, c.Rows)
		}
	}
	if got := portCSV(&shared.Map); !slices.EqualFunc(got, shared.CSV, slices.Equal) {
		t.Errorf("the CSV\n%v\nwant\n%v", got, shared.CSV)
	}
	if portSpeed(2500) != "2.5 Gb/s" || portSpeed(100) != "100 Mb/s" || portSpeed(0) != "" {
		t.Error("the speeds are not written as the webview writes them")
	}
}

// The switch is mapped with the ARP caches chosen and the names looked up,
// what it says of itself shown as it goes, and the CSV named after it.
func TestASwitchIsMapped(t *testing.T) {
	s := openNetwork(t, netPorts)
	p := &s.u.network.ports
	s.app.ports = portmap.Map{Source: "bridge", Stations: 1, Warnings: []string{"LLDP did not answer"}, Ports: []portmap.Port{
		{IfIndex: 1, Name: "Gi1/0/1", Up: true, Stations: []portmap.Station{{MAC: "00:11:22:33:44:55", IPs: []string{"192.0.2.10"}}}},
		{IfIndex: 2, Name: "Gi1/0/2"},
	}}
	if len(p.targets) != 2 || p.switchChosen() != "10.0.0.1" {
		t.Fatalf("the switches offered: %v", p.targets)
	}
	s.push(p.gateways.chips["10.0.0.5"])
	s.tick(&p.resolveNames)
	s.push(&p.scan)
	s.settle("the map", func() bool { return p.result != nil })
	if got := s.app.netCalls(); len(got) != 1 || got[0] != "ports 10.0.0.1 10.0.0.5 -" {
		t.Errorf("asked %q", got)
	}
	s.frame()
	if len(p.rows) != 1 || p.rows[0].station == nil {
		t.Errorf("the ports in use: %+v", p.rows)
	}
	s.tick(&p.usedOnly)
	if len(p.rows) != 2 {
		t.Errorf("every port: %d rows", len(p.rows))
	}

	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "p.csv")}
	s.u.files = fd
	s.push(&p.csv)
	s.settle("the CSV", func() bool { return slices.Contains(s.said, "Saved to "+fd.path) })
	b, _ := os.ReadFile(fd.path)
	if fd.asked[0].DefaultFilename != "ports-10.0.0.1.csv" || !strings.HasPrefix(string(b), "port,ifIndex,alias,status") || strings.Count(string(b), "\n") != 2 {
		t.Errorf("exported %q:\n%s", fd.asked[0].DefaultFilename, b)
	}
}
