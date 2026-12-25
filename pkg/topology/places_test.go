package topology

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Where in its site a device is, in what people write of it.
func TestAPlaceIsReadFromALocation(t *testing.T) {
	for said, want := range map[string]Place{
		"Paris":                                 {},
		"Paris, 3rd floor, rack 12":             {Floor: "3", Rack: "12"},
		"Paris DC1 rack 12 U38":                 {Rack: "12", Unit: "38"},
		"Bât. A / 2e étage / Baie 3, Lyon":      {Building: "A", Floor: "2", Rack: "3"},
		"PAR-DC1 U12-14":                        {Unit: "12-14"},
		"Telehouse 2 > Room B2 > rack12":        {Room: "B2", Rack: "12"},
		"Paris, floor 1, network cupboard":      {Floor: "1", Room: "network cupboard"},
		"Server room":                           {Room: "Server room"},
		"Gebäude 4, Raum 12, Köln":              {Building: "4", Room: "12"},
		"Lyon, row 3, rack 7, u4":               {Rack: "3-7", Unit: "4"},
		"Oslo, floor -1":                        {Floor: "-1"},
		"Level 3 Communications, Room 2, Nice":  {Floor: "3", Room: "2"},
		"Unknown":                               {},
		"Sitting on the Dock of the Bay":        {},
		"Ground floor, Madrid":                  {Floor: "Ground floor"},
		"Paris, Salle serveurs, Baie B-07, U21": {Room: "Salle serveurs", Rack: "B-07", Unit: "21"},
		"":                                      {},
	} {
		if got := SaidPlace(said); got != want {
			t.Errorf("%q is %+v, not %+v", said, got, want)
		}
	}
	for value, want := range map[string]int{"38": 38, "U38": 38, "38-40": 40, "u4-u6": 6, "": 0, "top": 0, "4000": 0, "99999999999999999999": 0} {
		if got := (Place{Unit: value}).TopUnit(); got != want {
			t.Errorf("unit %q is %d, not %d", value, got, want)
		}
	}
	for value, want := range map[string]bool{"2": true, "B2": true, "A": true, "B-07": true, "Server room": false, "room 2": false, "": false, "Attic": false} {
		if Numbered(value) != want {
			t.Errorf("%q is a number: %v", value, !want)
		}
	}
}

// placedOn is what Places makes of some devices: "keys (unsaid): nodes".
func placedOn(devices [][3]string, links [][2]string, written map[string]Place, level PlaceLevel) ([]string, map[string]SiteOf, map[string]Place) {
	var g Graph
	for _, d := range devices {
		g.Nodes = append(g.Nodes, Node{ID: d[0], Kind: d[1], Location: d[2]})
	}
	for _, l := range links {
		g.Links = append(g.Links, Link{A: l[0], B: l[1]})
	}
	groups, how, at := Places(&g, written, level)
	var out []string
	for _, o := range groups {
		word := strings.Join(o.Keys, "/")
		if o.Unsaid {
			word += " (unsaid)"
		}
		out = append(out, word+": "+strings.Join(o.Nodes, " "))
	}
	slices.Sort(out)
	return out, how, at
}

var officeDevices = [][3]string{
	{"core", "switch", "Paris, server room, rack 1, U40"}, {"srv", "host", "Paris, rack 1, U12"}, {"sw1", "switch", "Paris, floor 1, network cupboard"},
	{"sw2", "switch", "Paris, 2nd floor"}, {"phone", "phone", ""}, {"pc", "host", ""}, {"ap", "ap", "Paris"}, {"printer", "printer", "Paris, floor 1"},
	{"lyon", "switch", "Lyon"}, {"lost", "host", ""},
}

var officeLinks = [][2]string{{"core", "srv"}, {"core", "sw1"}, {"core", "sw2"}, {"sw1", "phone"}, {"phone", "pc"}, {"sw2", "ap"}, {"sw2", "printer"}}

// The devices are sorted by floor, by room and by rack: what a phone is plugged
// into says its floor and neither its room nor its rack, a rack one device alone
// says the room of is in that room for the others, and what nobody says is said.
func TestDevicesAreSortedByPlace(t *testing.T) {
	for _, c := range []struct {
		level PlaceLevel
		want  []string
	}{
		{ByFloor, []string{"lyon// (unsaid): lyon", "paris// (unsaid): core srv", "paris//1: sw1 phone pc printer", "paris//2: sw2 ap"}},
		{ByRoom, []string{"lyon/// (unsaid): lyon", "paris///server room: core srv", "paris//1/ (unsaid): phone pc printer",
			"paris//1/network cupboard: sw1", "paris//2/ (unsaid): sw2 ap"}},
		{ByRack, []string{"lyon//// (unsaid): lyon", "paris///server room/1: core srv", "paris//1// (unsaid): sw1 phone pc printer",
			 "paris//2// (unsaid): sw2 ap"}},
	} {
		got, how, at := placedOn(officeDevices, officeLinks, nil, c.level)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("level %d:\n%s\nnot\n%s", c.level, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
		if c.level == ByFloor && (how["phone"] != (SiteOf{SiteBeside, "sw1"}) || how["pc"] != (SiteOf{SiteBeside, "phone"}) || how["sw2"].How != SiteSaid || how["core"].How != 0) {
			t.Errorf("known by %+v", how)
		}
		if at["core"].TopUnit() != 40 || at["srv"].TopUnit() != 12 {
			t.Errorf("units %+v", at)
		}
	}
}

// What a person wrote comes first, part by part, however they write a number; and
// what a device says of a room is not believed once it was moved to another floor.
func TestAWrittenPlaceComesFirst(t *testing.T) {
	written := map[string]Place{
		"sw1": {Site: "Paris", Floor: "3e étage"}, "printer": {Site: "Paris", Building: "Bât. A", Floor: "03"}, "sw2": {Building: "Paris", Floor: "2"},
		"lost": {Site: "Paris", Floor: "Attic"},
	}
	got, how, _ := placedOn(officeDevices, officeLinks, written, ByRoom)
	want := []string{"lyon/// (unsaid): lyon", "paris///server room: core srv", "paris//2/ (unsaid): sw2 ap", "paris//3/ (unsaid): sw1 phone pc",
		"paris//attic/ (unsaid): lost", "paris/a/3/ (unsaid): printer"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("\n%s\nnot\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if _, how, _ = placedOn(officeDevices, officeLinks, written, ByFloor); how["sw1"].How != SiteWritten || how["sw2"].How != SiteWritten || how["phone"].How != SiteBeside {
		t.Errorf("known by %+v", how)
	}
}

// Two rooms with a rack of one number keep a third that does not say its room out
// of both.
func TestARackIsNotGuessed(t *testing.T) {
	got, _, _ := placedOn([][3]string{{"a", "switch", "Paris, room 1, rack 1"}, {"b", "switch", "Paris, room 2, rack 1"}, {"c", "host", "Paris, rack 1"},
		{"d", "host", "Lyon, rack 1"}}, nil, nil, ByRack)
	want := []string{"lyon////1: d", "paris////1: c", "paris///1/1: a", "paris///2/1: b"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}

// Whatever is written, every device is in one group at most, and the groups of one
// key are one.
func FuzzPlaces(f *testing.F) {
	for _, d := range officeDevices {
		f.Add(d[2], "2", "rack 3")
	}
	f.Add("row 1, rack / u", "-", "\x00")
	f.Fuzz(func(t *testing.T, said, floor, rack string) {
		g := Graph{Nodes: []Node{{ID: "a", Kind: "switch", Location: said}, {ID: "b", Kind: "host"}, {ID: "c", Kind: "host", Location: rack}},
			Links: []Link{{A: "a", B: "b"}, {A: "b", B: "c"}}}
		for _, level := range []PlaceLevel{ByFloor, ByRoom, ByRack} {
			groups, _, _ := Places(&g, map[string]Place{"c": {Floor: floor, Rack: rack}}, level)
			seen, keys := map[string]bool{}, map[string]bool{}
			for _, o := range groups {
				if keys[o.Key] || len(o.Nodes) == 0 || len(o.Keys) != int(level)+2 {
					t.Fatalf("%q", fmt.Sprint(groups))
				}
				keys[o.Key] = true
				for _, id := range o.Nodes {
					if seen[id] {
						t.Fatalf("%s twice in %v", id, slices.Collect(maps.Keys(keys)))
					}
					seen[id] = true
				}
			}
		}
	})
}
