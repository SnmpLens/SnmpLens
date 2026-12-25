package topology

import (
	"reflect"
	"testing"

	"SnmpLens/pkg/layers"
)

func vlansAt(ids []int, ports ...layers.VLANPort) *layers.VLANs {
	v := &layers.VLANs{Ports: ports}
	for _, id := range ids {
		v.List = append(v.List, layers.VLAN{ID: id})
	}
	return v
}

func trunk(name string, native int, tagged ...int) layers.VLANPort {
	return layers.VLANPort{Name: name, Trunk: true, Untagged: native, Tagged: tagged}
}

func access(name string, id int) layers.VLANPort { return layers.VLANPort{Name: name, Untagged: id} }

// What goes through a link is what both of its ends let through; a VLAN both
// devices have and one end stops is cut, and one only one of them has ends there.
func TestWhatGoesThroughALink(t *testing.T) {
	for what, c := range map[string]struct {
		a, b *layers.VLANs
		want VLANs
	}{
		"a trunk":                  {vlansAt([]int{1, 10, 20}, trunk("p", 1, 10, 20)), vlansAt([]int{1, 10, 20}, trunk("p", 1, 10, 20)), VLANs{Trunk: true, IDs: []int{1, 10, 20}}},
		"one it does not have":     {vlansAt([]int{1, 10, 20}, trunk("p", 1, 10, 20)), vlansAt([]int{1, 10}, trunk("p", 1, 10)), VLANs{Trunk: true, IDs: []int{1, 10}}},
		"one it stops":             {vlansAt([]int{1, 10, 20}, trunk("p", 1, 10, 20)), vlansAt([]int{1, 10, 20}, trunk("p", 1, 10)), VLANs{Trunk: true, IDs: []int{1, 10}, Cut: []int{20}}},
		"two native ones":          {vlansAt([]int{1, 10, 99}, trunk("p", 1, 10)), vlansAt([]int{1, 10, 99}, trunk("p", 99, 10)), VLANs{Trunk: true, IDs: []int{1, 10, 99}, NativeDiffers: true}},
		"a switch left as it came": {vlansAt([]int{1, 10}, access("p", 10)), vlansAt([]int{1}, access("p", 1)), VLANs{IDs: []int{10, 1}, Renamed: true}},
		"a trunk to one port":      {vlansAt([]int{1, 10}, trunk("p", 1, 10)), vlansAt([]int{1, 10}, access("p", 1)), VLANs{Trunk: true, IDs: []int{1}, Cut: []int{10}}},
		"a computer":               {vlansAt([]int{1, 10}, layers.VLANPort{Name: "p", Untagged: 10, Voice: 20}), nil, VLANs{IDs: []int{10, 20}}},
		"nobody says":              {nil, nil, VLANs{}},
	} {
		g := Graph{Links: []Link{{A: "a", B: "b", APort: "p", BPort: "p"}}}
		said := map[string]*layers.VLANs{}
		if c.a != nil {
			said["a"] = c.a
		}
		if c.b != nil {
			said["b"] = c.b
		}
		AddVLANs(&g, said)
		got := g.Links[0].VLANs
		if got == nil {
			if c.a != nil || c.b != nil {
				t.Errorf("%s: nothing", what)
			}
			continue
		}
		got.AtA, got.AtB = nil, nil
		if !reflect.DeepEqual(*got, c.want) {
			t.Errorf("%s: %+v, want %+v", what, *got, c.want)
		}
	}
}

// A VLAN is where it goes: the switches that have it, what is plugged into its
// ports, and in how many pieces it is.
func TestWhereAVLANIs(t *testing.T) {
	g := Graph{Links: []Link{
		{A: "core", B: "s1", APort: "1", BPort: "1"}, {A: "core", B: "s2", APort: "2", BPort: "1"},
		{A: "s1", B: "pc", APort: "5"}, {A: "s2", B: "pc2", APort: "5"}, {A: "s1", B: "far", Tunnel: &Tunnel{}},
	}}
	said := map[string]*layers.VLANs{
		"core": vlansAt([]int{1, 10}, trunk("1", 1, 10), trunk("2", 1)),
		"s1":   vlansAt([]int{1, 10}, trunk("1", 1, 10), access("5", 10)),
		"s2":   vlansAt([]int{1, 10}, trunk("1", 1, 10), access("5", 10)),
	}
	said["s1"].List[1].Name, said["s2"].List[1].Name = "Users", "Staff"
	AddVLANs(&g, said)
	if g.Links[4].VLANs != nil {
		t.Error("a tunnel is said to carry VLANs")
	}
	all := VLANsOf(&g, said)
	if len(all) != 2 || all[0].ID != 1 || all[0].Parts != 1 || len(all[0].Links) != 2 || len(all[0].Nodes) != 3 {
		t.Errorf("%+v", all)
	}
	if u := all[1]; u.ID != 10 || u.Parts != 2 || u.Cut != 1 || len(u.Nodes) != 5 || !reflect.DeepEqual(u.Names, []string{"Users", "Staff"}) {
		t.Errorf("%+v", u)
	}
}
