package topology

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/portmap"
)

// A site is read from what people write of where a device is, which nothing says
// how to write.
func TestTheNamesInALocation(t *testing.T) {
	for said, want := range map[string]string{
		"Paris":                                "Paris",
		"Paris, 3rd floor, rack 12":            "Paris",
		"Paris DC1 rack 12":                    "Paris DC1",
		"Rack 4 - PARIS":                       "PARIS",
		"Bât. A / 2e étage / Baie 3, Lyon":     "Lyon",
		"Saint-Denis, users":                   "Saint-Denis|users",
		"PAR-DC1 U12":                          "PAR-DC1",
		"Telehouse 2 > Room B2 > rack12":       "Telehouse 2",
		"Lyon [45.76, 4.83]":                   "Lyon",
		"48.8566, 2.3522":                      "",
		"Server room":                          "Server room",
		"Server room, Madrid":                  "Madrid",
		"Rack 7":                               "",
		"Unknown":                              "",
		"Sitting on the Dock of the Bay":       "",
		"Right here, right now.":               "",
		"":                                     "",
		"---":                                  "",
		"Berlin office":                        "Berlin office",
		"Gebäude 4, Raum 12, Köln":             "Köln",
		"上海, 机柜 3":                             "上海|机柜 3",
		"\"Oslo\"":                             "Oslo",
		"Building 7":                           "",
		"Nantes - siège – local technique":     "Nantes|siège",
		"Level 3 Communications, Room 2, Nice": "Nice",
	} {
		if got := strings.Join(siteParts(said), "|"); got != want {
			t.Errorf("%q is %q, not %q", said, got, want)
		}
	}
}

// sited draws devices of the kind and with the location each says, linked as given,
// and is the sites found: "name: nodes".
func sited(t *testing.T, devices [][3]string, links [][2]string, written map[string]string) (map[string]string, map[string]SiteOf) {
	t.Helper()
	var g Graph
	for _, d := range devices {
		g.Nodes = append(g.Nodes, Node{ID: d[0], Kind: d[1], Location: d[2]})
	}
	for _, l := range links {
		g.Links = append(g.Links, Link{A: l[0], B: l[1]})
	}
	groups, how := Sites(&g, written)
	out := map[string]string{}
	for _, o := range groups {
		name := o.Name
		if o.Around != "" {
			name = "around " + o.Around
		}
		if out[name] != "" {
			t.Errorf("%q is there twice", name)
		}
		out[name] = strings.Join(o.Nodes, " ")
	}
	return out, how
}

func TestDevicesAreSortedBySite(t *testing.T) {
	// The city is where fewer names are met, first or last, and what says nothing
	// is where it is plugged in.
	got, how := sited(t, [][3]string{
		{"p-core", "switch", "Paris, core"}, {"p-sw", "switch", "PARIS, users"}, {"p-ap", "ap", ""}, {"p-rtr", "router", "Paris, core"},
		{"l-rtr", "router", ""}, {"l-sw", "switch", "Lyon, users"}, {"l-srv", "host", "unknown"},
		{"m-rtr", "router", ""}, {"m-sw", "switch", ""}, {"m-pc", "host", ""}, {"alone", "host", ""},
	}, [][2]string{{"p-core", "p-sw"}, {"p-sw", "p-ap"}, {"p-core", "p-rtr"}, {"p-rtr", "l-rtr"}, {"l-rtr", "l-sw"}, {"l-sw", "l-srv"},
		{"p-rtr", "m-rtr"}, {"m-rtr", "m-sw"}, {"m-sw", "m-pc"}}, nil)
	want := map[string]string{"Paris": "p-core p-sw p-ap p-rtr", "Lyon": "l-rtr l-sw l-srv", "around m-sw": "m-rtr m-sw m-pc"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
	if how["p-core"].How != SiteSaid || how["p-ap"] != (SiteOf{SiteBeside, "p-sw"}) || how["l-srv"] != (SiteOf{SiteBeside, "l-sw"}) || how["m-pc"].How != 0 && how["m-pc"].How != SiteBeside || how["alone"].How != 0 {
		t.Errorf("%+v", how)
	}

	got, _ = sited(t, [][3]string{{"a", "switch", "Reception, Oslo"}, {"b", "switch", "Workshop, Oslo"}, {"c", "switch", "Reception, Bergen"},
		{"d", "switch", "Store, Bergen"}}, nil, nil)
	if want := map[string]string{"Oslo": "a b", "Bergen": "c d"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the city last: %q", got)
	}
	// What is cabled together is on one site, whatever its rooms are called.
	got, _ = sited(t, [][3]string{{"a", "switch", "Oslo, network corner"}, {"b", "switch", "Oslo, attic"}, {"c", "switch", "Bergen, network corner"},
		{"d", "switch", "Bergen, attic"}, {"e", "switch", "Hamar, attic"}}, [][2]string{{"a", "b"}, {"c", "d"}}, nil)
	if want := map[string]string{"Oslo": "a b", "Bergen": "c d", "Hamar": "e"}; !reflect.DeepEqual(got, want) {
		t.Errorf("rooms of one name: %q", got)
	}
	// A company that is everybody's comes first.
	got, _ = sited(t, [][3]string{{"a", "switch", "ACME, Oslo"}, {"b", "switch", "ACME, Bergen"}}, [][2]string{{"a", "b"}}, nil)
	if want := map[string]string{"Oslo": "a", "Bergen": "b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the company first: %q", got)
	}
	// A country that is everybody's tells nothing apart.
	got, _ = sited(t, [][3]string{{"a", "switch", "Oslo, Norway"}, {"b", "switch", "Bergen, Norway"}, {"c", "switch", "Bergen, Norway"}}, nil, nil)
	if want := map[string]string{"Oslo": "a", "Bergen": "b c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the country last: %q", got)
	}
}

// What a person wrote is above what a device says, and names a site for the devices
// that say it another way.
func TestAWrittenSiteComesFirst(t *testing.T) {
	devices := [][3]string{{"a", "switch", "PAR DC1, rack 4"}, {"b", "switch", "old place"}, {"c", "switch", "Building 3, paris nord, France"},
		{"d", "switch", "Paris, France"}}
	got, how := sited(t, devices, nil, map[string]string{"b": "Paris Nord", "a": "Paris"})
	if want := map[string]string{"Paris": "a d", "Paris Nord": "b c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
	if how["a"].How != SiteWritten || how["d"].How != SiteSaid {
		t.Errorf("%+v", how)
	}
}

// Nothing says where anything is: what the cables join is together, and a tunnel is
// no cable.
func TestSitesNobodySaid(t *testing.T) {
	var g Graph
	for i := range 6 {
		g.Nodes = append(g.Nodes, Node{ID: fmt.Sprint(i), Kind: "switch"})
	}
	g.Links = []Link{{A: "0", B: "1"}, {A: "1", B: "2"}, {A: "3", B: "4"}, {A: "1", B: "3", Tunnel: &Tunnel{}}}
	groups, _ := Sites(&g, nil)
	if len(groups) != 2 || groups[0].Around != "1" || !slices.Equal(groups[0].Nodes, []string{"0", "1", "2"}) || !slices.Equal(groups[1].Nodes, []string{"3", "4"}) {
		t.Errorf("%+v", groups)
	}
}

// LLDP has no word for a printer nor for a UPS, and each has a table nothing else
// has.
func TestAPrinterAndAUPSSayWhatTheyAre(t *testing.T) {
	for _, c := range []struct {
		oid, kind string
		services  int
	}{{prtConfigChanges + ".1", "printer", 64}, {upsManufacturer + ".0", "ups", 72}, {upsManufacturer + ".0", "router", 78}, {sysName + ".0", "host", 72}} {
		s := See(Device{Address: "10.0.0.9", Walk: portmap.Walk{{Name: "." + sysServices + ".0", Value: c.services}, {Name: "." + c.oid, Value: "x"},
			{Name: "." + sysLocation + ".0", Value: " Paris\nrack 4 "}}})
		if s.Kind != c.kind || s.node().Location != "Paris rack 4" {
			t.Errorf("%s: %q at %q", c.oid, s.Kind, s.node().Location)
		}
	}
}
