package mcpserver

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/mib"
)

var portColumns = []mib.TableColumn{
	{Name: "ifIndex", WireType: "Integer", IsIndex: true},
	{Name: "ifDescr", WireType: "OctetString"},
	{Name: "ifAdminStatus", WireType: "Integer"},
	{Name: "ifInOctets", WireType: "Counter32"},
	{Name: "ifPhysAddress", WireType: "OctetString"},
	{Name: "ifAlias", WireType: "OctetString"},
}

// portsOf is a device whose ports are named, by their index, "name/admin/alias" each.
func portsOf(target string, ports map[string]string) surveyed {
	d := surveyed{Target: target}
	var insts []string
	for i := range ports {
		insts = append(insts, i)
	}
	slices.Sort(insts)
	for _, i := range insts {
		p := strings.Split(ports[i], "/")
		d.Rows = append(d.Rows, row{Instance: i, Cells: map[string]any{"ifIndex": i, "ifDescr": p[0], "ifAdminStatus": p[1], "ifAlias": p[2],
			"ifInOctets": target + i, "ifPhysAddress": fmt.Sprintf("02:00:00:00:0%d:0%s", len(target)%10, i)}})
		d.types = append(d.types, map[string]string{"ifInOctets": "Counter32", "ifPhysAddress": "OctetString"})
	}
	return d
}

// Two switches of one model are compared port by port, by the names they give them, wherever
// each is numbered; what each has counted and the address of its card are no difference.
func TestWhatDiffersIsGivenAlone(t *testing.T) {
	a := portsOf("10.0.0.1", map[string]string{"1": "Gi1/up(1)/core", "2": "Gi2/up(1)/", "3": "Gi3/up(1)/"})
	b := portsOf("10.0.0.20", map[string]string{"2": "Gi1/up(1)/core", "3": "Gi2/down(2)/desk", "4": "Gi4/up(1)/"})
	got := differencesOf([]surveyed{a, b}, portColumns, 50)
	want := compared{Devices: []string{"10.0.0.1", "10.0.0.20"}, By: "ifDescr", Scalars: map[string][]any{}, Same: 1, Differences: 3, Rows: []differing{
		{Row: "Gi2", Index: []string{"2", "3"}, Values: map[string][]any{"ifAdminStatus": {"up(1)", "down(2)"}, "ifAlias": {"", "desk"}}},
		{Row: "Gi3", Index: []string{"3", ""}, Values: map[string][]any{}, Missing: []string{"10.0.0.20"}},
		{Row: "Gi4", Index: []string{"", "4"}, Values: map[string][]any{}, Missing: []string{"10.0.0.1"}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if got := differencesOf([]surveyed{a, b}, portColumns, 1); len(got.Rows) != 1 || got.Differences != 3 {
		t.Errorf("one asked for: %d of %d", len(got.Rows), got.Differences)
	}

	// Another maker calls its ports otherwise: their index says which are the same, and that
	// they are called otherwise is no difference.
	c := portsOf("10.0.0.300", map[string]string{"1": "a/up(1)/core", "2": "b/down(2)/", "3": "c/up(1)/"})
	got = differencesOf([]surveyed{a, c}, portColumns, 50)
	if got.By != "index" || got.Same != 2 || len(got.Rows) != 1 || !reflect.DeepEqual(got.Rows[0], differing{Row: "2", Values: map[string][]any{"ifAdminStatus": {"up(1)", "down(2)"}}}) {
		t.Errorf("two makers: %+v", got)
	}
}

// The objects of the devices themselves are compared too, how long each has run left aside.
func TestScalarsAreCompared(t *testing.T) {
	of := func(target, version string, up int) surveyed {
		return surveyed{Target: target, Values: []value{{Name: "sysDescr.0", Type: "OctetString", Value: version},
			{Name: "sysServices.0", Type: "Integer", Value: 6}, {Name: "sysUpTime.0", Type: "TimeTicks", Value: up}}}
	}
	got := scalarsApart([]surveyed{of("a", "15.2", 100), of("b", "15.2", 200), of("c", "17.3", 300)})
	if !reflect.DeepEqual(got, map[string][]any{"sysDescr.0": {"15.2", "15.2", "17.3"}}) {
		t.Errorf("got %+v", got)
	}
}

func TestDevicesAreComparedInOneCall(t *testing.T) { onBoth(t, testDevicesAreComparedInOneCall) }

func testDevicesAreComparedInOneCall(t *testing.T, b *bench) {
	core, linux := b.catalyst.Target(), b.linux.Target()
	objects := []string{"sysName", "sysUpTime", "ifDescr", "ifType", "ifInOctets"}
	var all, out surveyOut
	b.must("snmp_survey", map[string]any{"objects": objects, "rows": 200}, &all)
	b.must("snmp_survey", map[string]any{"objects": objects, "rows": 200, "differences": true}, &out)
	c := out.Compared
	if c == nil || !slices.Equal(c.Devices, []string{core, linux}) || c.By != "index" || len(out.Devices) != 2 || len(out.Devices[0].Rows) != 0 || out.Devices[0].RowsRead != len(all.Devices[0].Rows) {
		t.Fatalf("compared: %+v", out)
	}
	if len(c.Scalars) != 1 || len(c.Scalars["SNMPv2-MIB::sysName.0"]) != 2 {
		t.Errorf("the scalars: %+v", c.Scalars)
	}
	if c.Same+c.Differences != len(all.Devices[0].Rows) || len(c.Rows) != c.Differences {
		t.Errorf("%d the same and %d that differ, of %d ports", c.Same, c.Differences, len(all.Devices[0].Rows))
	}
	for _, r := range c.Rows {
		if _, ok := r.Values["ifInOctets"]; ok {
			t.Errorf("a counter is a difference: %+v", r)
		}
		if last := len(r.Missing); last > 0 && r.Missing[0] != linux {
			t.Errorf("missing: %+v", r)
		}
	}
	for what, args := range map[string]map[string]any{
		"two or more":  {"objects": objects, "differences": true, "targets": []string{core}},
		"whole tables": {"objects": objects, "differences": true, "where": []map[string]any{{"object": "ifType", "is": []string{"6"}}}},
	} {
		if msg := b.call("snmp_survey", args, nil); !strings.Contains(msg, what) {
			t.Errorf("%v: %q, want %q", args, msg, what)
		}
	}
}
