package app

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/database/dbtest"
	"SnmpLens/pkg/topology"
)

const (
	someSettings = `{
		"targets": "10.0.0.1 # Core\n10.0.0.2\nfe80::1%eth0 # A \"quoted\" one",
		"targetGroups": [{"id": "default", "name": "Default"}, {"id": "g1", "name": "Paris", "color": "#fff"}, {"name": "nobody's"}, {"id": "g1", "name": "twice"}],
		"targetGroupAssignments": {"10.0.0.2": "g1", "10.9.9.9": "gone", "10.0.0.1": 7},
		"targetOverrides": {"10.0.0.1": {"community": "enc:abc", "port": 1161, "large": 9007199254740993}, "10.0.0.2": {"profile": "p1"}, "10.0.0.7": {}},
		"targetLocations": {"10.0.0.1": {"site": "Paris"}},
		"targetAssets": {"10.0.0.1": "INV-001"},
		"targetSince": {"10.0.0.1": {"added": "2026-12-01T10:00:00Z", "from": "hand"}},
		"credentialProfiles": [{"id": "p2", "name": "second", "snmpVersion": "v2c", "community": "enc:def"}, {"id": "p1", "snmpVersion": "v3", "v3": {"user": "ops"}}],
		"community": "enc:xyz", "v3": {"user": "", "level": 3}, "server": {"name": "HQ"}, "nothing": null, "off": false, "rate": 1.50
	}`
	someMaps = `{
		"maps": [
			{"id": "m1", "name": "All", "devices": ["10.0.0.1"], "others": {"network": {"w": 10, "h": 20.5, "spots": {"10.0.0.1": {"x": 1, "y": 2, "hand": true}, "10.0.0.2": {"x": 3.25, "y": -4}}}, "site": {"shape": "star"}, "odd": 3}},
			{"id": "m2", "others": {"network": {"spots": {"10.0.0.1": {"x": 9, "y": 9}}}}, "part": {"id": "m1", "group": "x"}},
			{"id": "m0", "name": 4, "others": {}}
		],
		"names": {"10.0.0.0/24": "Office"}, "speeds": {"10.0.0.1|3": {"in": 1}}, "views": []
	}`
)

func documentsOf(t *testing.T) (*tabled, func() *tabled) {
	db := dbtest.Open(t)
	return &tabled{db: db}, func() *tabled { return &tabled{db: db} }
}

func same(a, b string) bool {
	x, err := team.Read(a)
	y, err2 := team.Read(b)
	return err == nil && err2 == nil && reflect.DeepEqual(x, y)
}

// What is written is what is read, by the program that wrote it and by the next.
func TestTheDocumentsOfATeamAreTables(t *testing.T) {
	d, again := documentsOf(t)
	if text, ok, err := d.get(settingsKey); ok || text != "" || err != nil {
		t.Errorf("before anything is: %q, %v, %v", text, ok, err)
	}
	for key, doc := range map[string]string{settingsKey: someSettings, mapsKey: someMaps} {
		if err := d.save(key, "", doc); err != nil {
			t.Fatal(err)
		}
	}
	for _, from := range []*tabled{d, again()} {
		if text, ok, err := from.get(settingsKey); !ok || err != nil || !same(text, someSettings) {
			t.Errorf("the settings are %s\n%v, %v", text, ok, err)
		}
		if text, ok, err := from.get(mapsKey); !ok || err != nil || !same(text, someMaps) {
			t.Errorf("the maps are %s\n%v, %v", text, ok, err)
		}
	}

	var label, group string
	var line int
	if err := d.db.QueryRow(`SELECT t.place, t.label, g.name FROM targets t JOIN target_groups g ON g.id = 'g1' WHERE t.address = '10.0.0.1'`).
		Scan(&line, &label, &group); err != nil || line != 0 || label != "Core" || group != "Paris" {
		t.Errorf("asked in SQL: %d, %q, %q, %v", line, label, group, err)
	}
	var kept int
	if err := d.db.QueryRow(`SELECT COUNT(*) FROM targets WHERE place IS NULL`).Scan(&kept); err != nil || kept != 2 {
		t.Errorf("of addresses that are no longer targets something is kept of %d, %v", kept, err)
	}

	if err := d.remove(settingsKey); err != nil {
		t.Fatal(err)
	}
	for _, from := range []*tabled{d, again()} {
		if text, ok, err := from.get(settingsKey); ok || err != nil {
			t.Errorf("once it is gone: %q, %v", text, err)
		}
		if _, ok, _ := from.get(mapsKey); !ok {
			t.Error("the other document went with it")
		}
	}
	if err := d.save(settingsKey, "", `["not a document"]`); err == nil {
		t.Error("a list is kept as a document")
	}
}

// Whatever is changed of them, a start reads what the server had, and only what changed is
// written.
func TestOnlyWhatChangedOfADocumentIsWritten(t *testing.T) {
	d, again := documentsOf(t)
	r := rand.New(rand.NewPCG(1, 2))
	address := func() string { return fmt.Sprintf("10.0.0.%d", r.IntN(12)) }
	some := func(n int, one func() string) string {
		var out []string
		seen := map[string]bool{}
		for range r.IntN(n + 1) {
			s := one()
			if k, _, _ := strings.Cut(s, ":"); !seen[k] {
				seen[k] = true
				out = append(out, s)
			}
		}
		return strings.Join(out, ", ")
	}
	spot := func() string { return fmt.Sprintf(`"%s": {"x": %d, "y": %d}`, address(), r.IntN(3), r.IntN(3)) }
	settings := func() string {
		var lines []string
		for _, i := range r.Perm(12)[:r.IntN(12)] {
			lines = append(lines, strings.TrimSpace(fmt.Sprintf("10.0.0.%d %s", i, []string{"", "# a", "# b"}[r.IntN(3)])))
		}
		text, _ := json.Marshal(strings.Join(lines, "\n"))
		return fmt.Sprintf(`{"targets": %s, "targetGroupAssignments": {%s}, "targetOverrides": {%s}, "credentialProfiles": [%s], "timeout": %d}`, text,
			some(5, func() string { return fmt.Sprintf(`"%s": "g%d"`, address(), r.IntN(3)) }),
			some(5, func() string { return fmt.Sprintf(`"%s": {"port": %d}`, address(), r.IntN(3)) }),
			some(3, func() string { return fmt.Sprintf(`{"id": "p%d", "name": "n%d"}`, r.IntN(4), r.IntN(3)) }), r.IntN(3))
	}
	mapped := func() string {
		return fmt.Sprintf(`{"maps": [%s], "names": {}}`, some(3, func() string {
			return fmt.Sprintf(`{"id": "m%d", "others": {"network": {"spots": {%s}}, "site": {"spots": {%s}}}}`, r.IntN(4), some(6, spot), some(6, spot))
		}))
	}
	for i := range 120 {
		for key, make := range map[string]func() string{settingsKey: settings, mapsKey: mapped} {
			is := make()
			if err := d.save(key, "", is); err != nil {
				t.Fatalf("%d: %v\n%s", i, err, is)
			}
			text, _, err := d.get(key)
			if err != nil || !same(text, is) {
				t.Fatalf("%d: %s\nis %s, %v", i, is, text, err)
			}
		}
	}
	for _, key := range []string{settingsKey, mapsKey} {
		was, _, _ := d.get(key)
		if is, _, err := again().get(key); err != nil || is != was {
			t.Errorf("a start reads\n%s\nand not\n%s\n%v", is, was, err)
		}
	}

	count := func(change func(string) string, key string) map[string][2]int {
		held, err := d.load()
		if err != nil {
			t.Fatal(err)
		}
		doc, err := team.Read(change(held[key].text))
		if err != nil {
			t.Fatal(err)
		}
		is, err := rowsOf(key, doc)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][2]int{}
		for _, table := range teamTables {
			if put, gone := held[key].rows.changes(table, is); len(put)+len(gone) > 0 {
				out[table.Name] = [2]int{len(put), len(gone)}
			}
		}
		return out
	}
	for key, doc := range map[string]string{settingsKey: someSettings, mapsKey: someMaps} {
		if err := d.save(key, "", doc); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		key, was, is string
		want         map[string][2]int
	}{
		{settingsKey, "", "", map[string][2]int{}},
		{settingsKey, "# Core", "# The core", map[string][2]int{"targets": {1, 0}}},
		{settingsKey, `10.0.0.2\n`, "", map[string][2]int{"targets": {2, 0}}}, // the one after moves up
		{settingsKey, `"HQ"`, `"Paris"`, map[string][2]int{"document_fields": {1, 0}}},
		{settingsKey, `"second"`, `"other"`, map[string][2]int{"credential_profiles": {1, 0}}},
		{mapsKey, `"x":3.25`, `"x":3.5`, map[string][2]int{"map_places": {1, 0}}},
		{mapsKey, `"m2"`, `"m3"`, map[string][2]int{"maps": {1, 1}, "map_places": {1, 1}}},
	} {
		got := count(func(text string) string {
			if c.was != "" && strings.Count(text, c.was) != 1 {
				t.Errorf("%q is there %d times: %s", c.was, strings.Count(text, c.was), text)
			}
			return strings.Replace(text, c.was, c.is, 1)
		}, c.key)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q becomes %q: %v is written, not %v", c.was, c.is, got, c.want)
		}
	}
}

func TestWhatTheDevicesSaidLastIsKept(t *testing.T) {
	d, again := documentsOf(t)
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	said := func(name string, at time.Time) MapSeen {
		return MapSeen{Sighting: topology.Sighting{Address: name, Name: "sw-" + name}, At: at}
	}
	if err := d.keepSeen(map[string]MapSeen{"a": said("a", at), "b": said("b", at), "c": said("c", at)}, nil); err == nil {
		t.Error("kept before the tables are there")
	}
	if last, err := d.seen(); err != nil || len(last) != 0 {
		t.Fatalf("%v, %v", last, err)
	}
	if err := d.keepSeen(map[string]MapSeen{"a": said("a", at), "b": said("b", at), "c": said("c", at)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.keepSeen(map[string]MapSeen{"b": said("b", at.Add(time.Hour))}, []string{"c"}); err != nil {
		t.Fatal(err)
	}
	last, err := again().seen()
	if err != nil || len(last) != 2 || !last["a"].At.Equal(at) || !last["b"].At.Equal(at.Add(time.Hour)) || last["b"].Name != "sw-b" {
		t.Errorf("%+v, %v", last, err)
	}
}
