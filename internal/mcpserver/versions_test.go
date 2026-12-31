package mcpserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/snmp"
)

// without is settings with every version these targets are asked in switched off.
func without(t *testing.T, settings []byte, targets []target) []byte {
	t.Helper()
	var names []string
	for _, x := range targets {
		if x.Barred {
			t.Errorf("%s is barred, and every version is allowed", x.Address)
		}
		names = append(names, x.Version)
	}
	var doc map[string]any
	if err := json.Unmarshal(settings, &doc); err != nil {
		t.Fatal(err)
	}
	doc["snmpVersionsOff"] = snmp.VersionsOf(names).Names()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// A version that is switched off is no more spoken for an agent than for the person, who
// is an administrator of the server when there is one, and what was not asked is never
// said to be a device that is down.
func TestAnAgentIsHeldToTheAllowedVersions(t *testing.T) {
	t.Run("alone", func(t *testing.T) {
		b := newBench(t)
		b.heldTo(func(targets []target) {
			path := filepath.Join(b.dir, "state", "settings.state")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, without(t, raw, targets), 0o600); err != nil {
				t.Fatal(err)
			}
		})
	})
	t.Run("on a server", func(t *testing.T) {
		b, s := newTeamBench(t)
		b.heldTo(func(targets []target) {
			docs, err := s.host.StateLoad()
			if err != nil {
				t.Fatal(err)
			}
			if err := s.host.StateSave("settings", string(without(t, []byte(docs["settings"]), targets))); err != nil {
				t.Fatal(err)
			}
		})
	})
}

func (b *bench) heldTo(switchOff func([]target)) {
	t := b.t
	t.Helper()
	var list targetsOut
	b.must("targets", nil, &list)
	switchOff(list.Targets)
	eventually(t, "every target is said to be barred", func() bool {
		var now targetsOut
		b.must("targets", nil, &now)
		return len(now.Targets) == len(list.Targets) && !slices.ContainsFunc(now.Targets, func(x target) bool { return !x.Barred })
	})
	asked := b.catalyst.Stats().Packets
	for tool, args := range map[string]map[string]any{
		"snmp_get":   {"target": b.catalyst.Target(), "oids": []string{"sysDescr.0"}},
		"snmp_walk":  {"target": b.catalyst.Target(), "oid": "system"},
		"snmp_table": {"target": b.catalyst.Target(), "table": "ifTable"},
	} {
		if said := b.text(tool, args); !strings.Contains(said, "SNMP version disabled by policy") {
			t.Errorf("%s: %s", tool, said)
		}
	}
	for _, tool := range []string{"topology", "problems"} {
		said := b.text(tool, nil)
		if !strings.Contains(said, "SNMP version disabled by policy") || strings.Contains(said, "did not answer") {
			t.Errorf("%s: %s", tool, said)
		}
	}
	if now := b.catalyst.Stats().Packets; now != asked {
		t.Errorf("%d packets reached the device", now-asked)
	}
}
