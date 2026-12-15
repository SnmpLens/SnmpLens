package snmp

import (
	"encoding/json"
	"net"
	"strings"
	"testing"

	"github.com/gosnmp/gosnmp"
)

// heard hands one packet to the listener's handler, as gosnmp would, and
// returns what was journalled and what the Traps tab was sent.
func heard(t *testing.T, p *gosnmp.SnmpPacket) (*captureRecorder, map[string]interface{}) {
	t.Helper()
	rec := &captureRecorder{}
	c := newHeadlessClient()
	c.SetRecorder(rec)
	var shown map[string]interface{}
	c.SetEmitter(func(name string, data ...interface{}) {
		if name == "newTrap" && len(data) == 1 {
			shown, _ = data[0].(map[string]interface{})
		}
	})
	c.handleTrap(p, &net.UDPAddr{IP: net.ParseIP("192.0.2.30"), Port: 49152})
	if len(rec.events) != 1 {
		t.Fatalf("%d events journalled, want 1", len(rec.events))
	}
	return rec, shown
}

const (
	v1LinkDown    = ".1.3.6.1.6.3.1.1.5.3"
	ciscoEnt      = ".1.3.6.1.4.1.9.1.516"
	configManEnt  = ".1.3.6.1.4.1.9.9.43.2"
	configChanged = ".1.3.6.1.4.1.9.9.43.2.0.1"
)

func v1Trap(generic, specific int, enterprise string) *gosnmp.SnmpPacket {
	// gosnmp decodes the header into the embedded SnmpTrap and the varbinds
	// into the packet's own Variables.
	return &gosnmp.SnmpPacket{
		Version: gosnmp.Version1, PDUType: gosnmp.Trap, Community: "v1-sender-secret",
		SnmpTrap: gosnmp.SnmpTrap{Enterprise: enterprise, AgentAddress: "10.0.0.5",
			GenericTrap: generic, SpecificTrap: specific, Timestamp: 4242},
		Variables: []gosnmp.SnmpPDU{
			{Name: ".1.3.6.1.2.1.2.2.1.1.3", Type: gosnmp.Integer, Value: 3},
		},
	}
}

// An SNMPv1 trap is journalled under the snmpTrapOID RFC 3584 3.1 gives it,
// never its enterprise: a v1 linkDown is linkDown, the OID a route, a dedup key
// and {{trapOid}} see for a v2c one, and an enterpriseSpecific trap is its
// enterprise, 0, and its specific-trap.
func TestAV1TrapIsJournalledUnderItsTranslatedOID(t *testing.T) {
	for _, c := range []struct {
		name     string
		packet   *gosnmp.SnmpPacket
		want     string
		generic  int
		specific int
	}{
		{"linkDown", v1Trap(2, 0, ciscoEnt), v1LinkDown, 2, 0},
		{"coldStart", v1Trap(0, 0, ciscoEnt), ".1.3.6.1.6.3.1.1.5.1", 0, 0},
		{"egpNeighborLoss", v1Trap(5, 0, ciscoEnt), ".1.3.6.1.6.3.1.1.5.6", 5, 0},
		{"enterpriseSpecific", v1Trap(6, 1, configManEnt), configChanged, 6, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec, shown := heard(t, c.packet)
			ev := rec.events[0]
			if ev.OID != c.want {
				t.Errorf("OID = %q, want %q", ev.OID, c.want)
			}
			if ev.DedupKey != "trap|192.0.2.30|"+c.want || ev.Params["trapOid"] != c.want {
				t.Errorf("dedup key %q, trapOid %v", ev.DedupKey, ev.Params["trapOid"])
			}
			if ev.Params["genericTrap"] != c.generic || ev.Params["specificTrap"] != c.specific ||
				ev.Params["enterprise"] != c.packet.Enterprise || ev.Params["agentAddress"] != "10.0.0.5" {
				t.Errorf("the v1 header is not in the params: %v", ev.Params)
			}

			var vars []Result
			if err := json.Unmarshal([]byte(rec.payloads[0]), &vars); err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, v := range vars {
				names = append(names, v.Oid)
			}
			// RFC 3584 3.1: sysUpTime.0, snmpTrapOID.0, the trap's own, then
			// snmpTrapAddress.0 and snmpTrapEnterprise.0 — and not the
			// community that sits between those two in the RFC.
			wantNames := []string{oidSysUpTimeInstance, oidSnmpTrapOID, ".1.3.6.1.2.1.2.2.1.1.3",
				oidSnmpTrapAddress, oidSnmpTrapEnterprise}
			if strings.Join(names, " ") != strings.Join(wantNames, " ") {
				t.Fatalf("varbinds\n %v\nwant\n %v", names, wantNames)
			}
			if vars[0].Value != float64(4242) || vars[1].Value != c.want ||
				vars[3].Value != "10.0.0.5" || vars[4].Value != c.packet.Enterprise {
				t.Errorf("translated values: %+v", vars)
			}

			// The Traps tab: the same list, and the header beside it.
			v1, _ := shown["v1"].(map[string]any)
			if v1 == nil || v1["genericTrap"] != c.generic || v1["specificTrap"] != c.specific {
				t.Errorf("the Traps tab was not sent the v1 header: %v", shown["v1"])
			}
			if got, _ := shown["variables"].([]Result); len(got) != len(vars) {
				t.Errorf("the Traps tab was sent %d varbinds, the journal %d", len(got), len(vars))
			}
		})
	}
}

// One notification, one identity, whatever the version it came in.
func TestAV1AndAV2cLinkDownAreOneNotification(t *testing.T) {
	v1, _ := heard(t, v1Trap(2, 0, ciscoEnt))
	v2 := &gosnmp.SnmpPacket{Version: gosnmp.Version2c, PDUType: gosnmp.SNMPv2Trap, Variables: []gosnmp.SnmpPDU{
		{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.TimeTicks, Value: uint32(4242)},
		{Name: ".1.3.6.1.6.3.1.1.4.1.0", Type: gosnmp.ObjectIdentifier, Value: v1LinkDown},
		{Name: ".1.3.6.1.2.1.2.2.1.1.3", Type: gosnmp.Integer, Value: 3},
	}}
	v2c, _ := heard(t, v2)
	a, b := v1.events[0], v2c.events[0]
	if a.OID != b.OID || a.DedupKey != b.DedupKey {
		t.Errorf("v1 is %q / %q, v2c %q / %q", a.OID, a.DedupKey, b.OID, b.DedupKey)
	}
}

// The community a v1 trap was sent with is the sender's credential: it is in no
// varbind and no param, and one a proxy forwarded as snmpTrapCommunity.0 is
// blanked, in any version.
func TestNoTrapCommunityIsJournalled(t *testing.T) {
	rec, shown := heard(t, v1Trap(6, 1, configManEnt))
	forwarded := &gosnmp.SnmpPacket{Version: gosnmp.Version2c, PDUType: gosnmp.SNMPv2Trap, Variables: []gosnmp.SnmpPDU{
		{Name: ".1.3.6.1.6.3.1.1.4.1.0", Type: gosnmp.ObjectIdentifier, Value: v1LinkDown},
		{Name: ".1.3.6.1.6.3.18.1.4.0", Type: gosnmp.OctetString, Value: []byte("forwarded-secret")},
	}}
	rec2, shown2 := heard(t, forwarded)

	for _, got := range []any{rec.events, rec.payloads, shown, rec2.events, rec2.payloads, shown2} {
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "v1-sender-secret") || strings.Contains(string(raw), "forwarded-secret") {
			t.Errorf("a community reached the journal or the Traps tab: %s", raw)
		}
	}
	if !strings.Contains(rec2.payloads[0], ".1.3.6.1.6.3.18.1.4.0") {
		t.Error("the forwarded snmpTrapCommunity.0 varbind went: it should stay, blanked")
	}
}

// What has no translation is journalled with no trap OID, as a v2c trap naming
// none is, rather than one made up.
func TestAV1TrapWithNoTranslationJournalsWithoutAnOID(t *testing.T) {
	for _, c := range []struct {
		name       string
		enterprise string
		generic    int
		specific   int
	}{
		{"a generic-trap RFC 1157 does not define", ciscoEnt, 7, 0},
		{"a negative generic-trap", ciscoEnt, -1, 0},
		{"enterpriseSpecific with no enterprise", "", 6, 1},
		{"a negative specific-trap", configManEnt, 6, -1},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec, _ := heard(t, v1Trap(c.generic, c.specific, c.enterprise))
			if got := rec.events[0].OID; got != "" {
				t.Errorf("OID = %q, want none", got)
			}
		})
	}
	if got := v1TrapOID("1.3.6.1.4.1.9.9.43.2.", 6, 1); got != configChanged {
		t.Errorf("an enterprise written without its leading dot gave %q", got)
	}
}
