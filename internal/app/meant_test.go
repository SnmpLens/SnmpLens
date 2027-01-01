package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

// settingMib has an object of each kind whose letters are not what is written.
const settingMib = `SETTING-MIB DEFINITIONS ::= BEGIN
IMPORTS
    MODULE-IDENTITY, OBJECT-TYPE, Unsigned32, TimeTicks, enterprises FROM SNMPv2-SMI
    TEXTUAL-CONVENTION, DateAndTime, MacAddress, DisplayString FROM SNMPv2-TC
    InetAddress FROM INET-ADDRESS-MIB;
settingMib MODULE-IDENTITY LAST-UPDATED "202701010000Z" ORGANIZATION "x" CONTACT-INFO "x" DESCRIPTION "x" ::= { enterprises 99999 }
PortList ::= TEXTUAL-CONVENTION STATUS current DESCRIPTION "Eight ports an octet." SYNTAX OCTET STRING
FrontPorts ::= TEXTUAL-CONVENTION STATUS current DESCRIPTION "The first octet specifying ports 1 through 8; the most significant bit represents the lowest numbered port." SYNTAX OCTET STRING
`

var settings = []struct{ name, syntax string }{
	{"sCard", "MacAddress"}, {"sDate", "DateAndTime"}, {"sCount", "Unsigned32"}, {"sWhere", "InetAddress"},
	{"sPorts", "PortList"}, {"sPlain", "OCTET STRING"}, {"sName", "DisplayString"},
	{"sFront", "FrontPorts"}, {"sSpan", "TimeTicks"},
}

func setting(name string) string {
	for i, s := range settings {
		if s.name == name {
			return "1.3.6.1.4.1.99999." + string(rune('1'+i)) + ".0"
		}
	}
	return name
}

// aDeviceToSet is an application that has loaded settingMib, and a device with its objects.
func aDeviceToSet(t *testing.T) (*liveApp, *simtest.Device) {
	t.Helper()
	l := newLiveApp(t)
	if err := os.CopyFS(l.mibDir(), os.DirFS("../../mibs")); err != nil {
		t.Fatal(err)
	}
	text, has := settingMib, []simulator.Override{}
	for _, s := range settings {
		text += s.name + " OBJECT-TYPE SYNTAX " + s.syntax + ` MAX-ACCESS read-write STATUS current DESCRIPTION "x" ::= { settingMib ` + string(setting(s.name)[len("1.3.6.1.4.1.99999.")]) + " }\n"
		o := simulator.Override{OID: setting(s.name), Type: "OctetString", Value: "-"}
		switch s.name {
		case "sCount":
			o.Type, o.Value = "Gauge32", "1"
		case "sSpan":
			o.Type, o.Value = "TimeTicks", "100"
		case "sFront":
			o.Value = "abcd"
		}
		has = append(has, o)
	}
	if err := os.WriteFile(filepath.Join(l.mibDir(), "SETTING-MIB"), []byte(text+"END\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l.mibService = mib.NewService(l.mibDir())
	if _, err := l.mibService.LoadAll(); err != nil {
		t.Fatal(err)
	}
	d := simtest.Start(t, simulator.Device{Community: "public", WriteCommunity: "private", Overrides: has})
	saveSettings(t, l.App, map[string]any{"targets": d.Target(), "community": "private", "timeout": 2})
	return l, d
}

// deviceHas is what the device holds: an OCTET STRING's octets, or the value as it is shown.
func deviceHas(t *testing.T, a *App, d *simtest.Device, oid string) string {
	t.Helper()
	got := snmp.NewClient().Get([]string{d.Target()}, oid, "public", "v2c", 161, 2, 0, snmp.V3Params{})
	if got[0].Error != "" {
		t.Fatal(got[0].Error)
	}
	if b, ok := got[0].Result.Octets(); ok {
		return string(b)
	}
	return rawValue(got[0].Result)
}

// What is typed is written as what it means for its object, or not at all, on every road.
func TestWhatIsTypedIsWrittenAsItsObjectSays(t *testing.T) {
	l, d := aDeviceToSet(t)
	target := d.Target()
	roads := map[string]func(oid, value string) error{
		"the Operations tab": func(oid, value string) error {
			ran, err := l.runOperation(Operation{Kind: OpSet, OID: oid, Value: value, ValueType: "string"}, nil)
			if err != nil {
				return err
			}
			return saidOfSet(ran.Results)
		},
		"the classic window": func(oid, value string) error {
			return saidOfSet(l.SnmpSet(snmp.SetRequest{SnmpRequest: snmp.SnmpRequest{Targets: []string{target}, OID: oid, Community: "private", Version: "v2c", Port: 161, Timeout: 2}, Value: value, ValueType: "OCTET STRING"}))
		},
		"a row of the classic window": func(oid, value string) error {
			return saidOfSet(l.SnmpSetMultiple(snmp.SetMultiRequest{SnmpRequest: snmp.SnmpRequest{Targets: []string{target}, Community: "private", Version: "v2c", Port: 161, Timeout: 2}, Vars: []snmp.SetVar{{Oid: oid, Value: value, Type: "OctetString"}}}))
		},
		"a row": func(oid, value string) error {
			res, err := l.writeRow(target, []snmp.SetVar{{Oid: oid, Value: value, Type: "OctetString"}})
			if err != nil {
				return err
			}
			return saidOfSet([]*snmp.BulkResult{res})
		},
	}
	const card = "\x00\x11\x22\x33\x44\x55"
	for _, c := range []struct{ object, typed, want string }{
		{"sCard", "00:11:22:33:44:55", card},
		{"1.3.6.1.2.1.4.22.1.2.3.10.0.0.254", "00-11-22-33-44-55", card}, // ipNetToMediaPhysAddress, of an entry there is not
		{"sCard", "00:11:22:33:44", "!"},
		{"sDate", "2027-01-01 09:05:03 +01:00", "\x07\xeb\x01\x01\x09\x05\x03\x00+\x01\x00"},
		{"sDate", "tomorrow", "!"},
		{"sCount", "4000000000", "4000000000"},
		{"sCount", "-1", "!"},
		{"sWhere", "192.168.1.1", "\xc0\xa8\x01\x01"},
		{"sWhere", "1234", "!"},
		{"sPorts", "C0:00:01", "\xc0\x00\x01"},
		{"sPorts", "1234", "\x12\x34"}, // which went as the number 1234
		{"sPlain", "core", "core"},
		{"sPlain", "AB:CD", "!"},
		{"sName", "AB:CD", "AB:CD"},
		{"sFront", "ports 1-8, 24", "\xff\x00\x01"},
		{"sFront", "ports 0", "!"},
		{"sSpan", "00:05:30", "33000"},
		{"sSpan", "soon", "!"},
	} {
		for road, write := range roads {
			oid := setting(c.object)
			before := ""
			if c.want == "!" {
				before = deviceHas(t, l.App, d, oid)
			}
			err := write(oid, c.typed)
			switch {
			case c.want == "!" && err == nil:
				t.Errorf("%s, by %s: %q is written", c.object, road, c.typed)
			case c.want != "!" && err != nil:
				t.Errorf("%s, by %s: %q is refused: %v", c.object, road, c.typed, err)
			}
			if got := deviceHas(t, l.App, d, oid); c.want != "!" && got != c.want || c.want == "!" && got != before {
				t.Errorf("%s, by %s: %q is written % x, not % x", c.object, road, c.typed, got, c.want)
			}
		}
	}
	// What is not sent is no operation: the history has what a device was asked.
	h, err := l.LoadHistory()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range h {
		if e["value"] == "tomorrow" {
			t.Errorf("a date never sent is remembered: %v", e)
		}
	}
}

func saidOfSet(results []*snmp.BulkResult) error {
	if results[0].Error != "" {
		return errors.New(results[0].Error)
	}
	return nil
}

// A value that may be two things is written as the person says, and one that was read goes back
// as the octets it was.
func TestAValueReadGoesBackAsItWas(t *testing.T) {
	l, d := aDeviceToSet(t)
	plain := setting("sPlain")
	for _, c := range []struct {
		op   Operation
		want string
	}{
		{Operation{Value: "AB:CD", Reading: mib.AsHex}, "\xab\xcd"},
		{Operation{Value: "AB:CD", Reading: mib.AsText}, "AB:CD"},
		{Operation{Value: "AB:CD", Octets: []byte("\xab\xcd")}, "\xab\xcd"},
		{Operation{Value: "printer", Octets: []byte("printer\x00")}, "printer\x00"},
		{Operation{Value: "", Octets: []byte{}}, ""},
	} {
		c.op.Kind, c.op.OID, c.op.ValueType = OpSet, plain, "OCTET STRING"
		ran, err := l.runOperation(c.op, nil)
		if err != nil || saidOfSet(ran.Results) != nil {
			t.Fatalf("%+v: %v %v", c.op, ran.Results, err)
		}
		if got := deviceHas(t, l.App, d, plain); got != c.want {
			t.Errorf("%+v is written % x, not % x", c.op, got, c.want)
		}
	}
	// An object no loaded MIB describes is written by the type it is given.
	const unknown = "1.3.6.1.4.1.88888.1.0"
	if ran, err := l.runOperation(Operation{Kind: OpSet, OID: unknown, Value: "00:11", ValueType: "string"}, nil); err != nil || saidOfSet(ran.Results) != nil {
		t.Fatalf("%v %v", ran.Results, err)
	}
	if got := deviceHas(t, l.App, d, unknown); got != "00:11" {
		t.Errorf("written %q", got)
	}
}

// The card of a proposal shows what goes, and that is what goes.
func TestAProposalIsWrittenAsItsObjectSays(t *testing.T) {
	l, d := aDeviceToSet(t)
	if _, err := agent.Change(l.dataDir, func(a *agent.Access) { a.Enabled, a.Writes, a.Targets = true, true, []string{d.Target()} }); err != nil {
		t.Fatal(err)
	}
	life := &Lifecycle{a: l.App}
	r := NewAgentReaders(l.dataDir).Now()
	propose := func(object, value string) agent.SetProposal {
		return agent.SetProposal{Target: d.Target(), Changes: []agent.SetChange{{Object: object + ".0", Value: value}}}
	}
	for _, c := range []struct{ object, typed, shown, want string }{
		{"sCard", "0011.2233.4455", "00:11:22:33:44:55", "\x00\x11\x22\x33\x44\x55"},
		{"sDate", "2027-1-1,9:5:3.0,+1:0", "2027-01-01 09:05:03 +01:00", "\x07\xeb\x01\x01\x09\x05\x03\x00+\x01\x00"},
		{"sCount", "10", "10", "10"},
		{"sWhere", "2001:db8::1", "2001:db8::1", "\x20\x01\x0d\xb8" + strings.Repeat("\x00", 11) + "\x01"},
		{"sPorts", "F0:00", "F0:00", "\xf0\x00"},
		{"sName", "AB:CD", "AB:CD", "AB:CD"},
		{"sFront", "ports 1-8, 24", "ports 1-8, 24", "\xff\x00\x01\x00"}, // of four octets, as what was there
		{"sFront", "ports none", "ports none", "\x00\x00\x00\x00"},
		{"sSpan", "1d 02:30:00", "1d 02:30:00 (9540000)", "9540000"},
	} {
		in := propose(c.object, c.typed)
		plan, err := r.CheckSet(context.Background(), in)
		if err != nil || plan.Changes[0].Shown != c.shown {
			t.Errorf("%s, %q: the agent is answered %+v, %v", c.object, c.typed, plan.Changes, err)
			continue
		}
		mine, err := life.PlanSet(in)
		if err != nil || mine.Changes[0] != plan.Changes[0] {
			t.Errorf("%s, %q: the window plans %+v, %v", c.object, c.typed, mine.Changes, err)
			continue
		}
		if err := life.SendSet(mine); err != nil {
			t.Errorf("%s, %q: %v", c.object, c.typed, err)
		}
		if got := deviceHas(t, l.App, d, setting(c.object)); got != c.want {
			t.Errorf("%s, %q is written % x, not % x", c.object, c.typed, got, c.want)
		}
	}
	for object, value := range map[string]string{"sCard": "00:11", "sDate": "tomorrow", "sWhere": "1234", "sPlain": "AB:CD", "sCount": "-1"} {
		if plan, err := r.CheckSet(context.Background(), propose(object, value)); err == nil {
			t.Errorf("%s would be written %q: %+v", object, value, plan)
		}
	}
}

// A server from before would write the letters of octets it does not know of: it is given none,
// and everything else as it understands it.
func TestAServerFromBeforeIsGivenNoOctetsItWouldLose(t *testing.T) {
	l, _ := aDeviceToSet(t)
	l.team = &teamWindow{a: l.App, shares: []string{settingsKey}}
	defer func() { l.team = nil }()
	for object, value := range map[string]string{"sCard": "00:11:22:33:44:F5", "sDate": "2027-01-01 09:05:03", "sWhere": "192.168.1.1"} {
		if v, err := l.meant(snmp.SetVar{Oid: setting(object), Value: value}, ""); !team.Earlier.Is(err) {
			t.Errorf("%s would be sent %+v, %v", object, v, err)
		}
	}
	for object, value := range map[string]string{"sCard": "00:11:22:33:44:55", "sName": "Café", "sCount": "10"} {
		if v, err := l.meant(snmp.SetVar{Oid: setting(object), Value: value}, ""); err != nil {
			t.Errorf("%s is not sent: %+v, %v", object, v, err)
		}
	}
	l.team.shares = TeamShares()
	if _, err := l.meant(snmp.SetVar{Oid: setting("sDate"), Value: "2027-01-01 09:05:03"}, ""); err != nil {
		t.Errorf("one of today: %v", err)
	}
}
