package mib

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// fromOne is what the vendors write of a set of ports that is numbered as Q-BRIDGE-MIB's is.
const fromOne = "Each octet within this value specifies a set of eight ports, with the first octet specifying ports 1 through 8, the second octet\nspecifying ports 9 through 16, etc. Within each octet, the %s significant bit represents the lowest numbered port."

// typedMib has what WRITING-MIB has not: numbers within bounds, and sets of ports of several kinds.
var typedMib = `TYPED-MIB DEFINITIONS ::= BEGIN
IMPORTS MODULE-IDENTITY, OBJECT-TYPE, Integer32, Unsigned32, Counter64, TimeTicks, IpAddress, enterprises FROM SNMPv2-SMI
    TEXTUAL-CONVENTION, MacAddress, PhysAddress, DateAndTime, DisplayString FROM SNMPv2-TC;
typed MODULE-IDENTITY LAST-UPDATED "202701010000Z" ORGANIZATION "x" CONTACT-INFO "x" DESCRIPTION "x" ::= { enterprises 99998 }
AgentPortMask ::= TEXTUAL-CONVENTION STATUS current DESCRIPTION "` + strings.ReplaceAll(fromOne, "%s", "most") + `" SYNTAX OCTET STRING
PortSelect ::= TEXTUAL-CONVENTION STATUS current DESCRIPTION "` + strings.ReplaceAll(fromOne, "%s", "least") + `" SYNTAX OCTET STRING
PortSet ::= TEXTUAL-CONVENTION STATUS current DESCRIPTION "The most significant bit of octet #1 corresponds to ifIndex 0." SYNTAX OCTET STRING
PortList ::= OCTET STRING (SIZE (0..127))
Tenths ::= TEXTUAL-CONVENTION DISPLAY-HINT "d-1" STATUS current DESCRIPTION "x" SYNTAX Integer32 (-600..600)
`

var typedObjects = []struct{ name, syntax, units string }{
	{"tVlan", "Integer32 (1..4094)", ""},
	{"tEither", "Integer32 (0 | 100..4094)", ""},
	{"tBelow", "Integer32 (-40..-10)", ""},
	{"tFree", "Integer32", ""},
	{"tUnsigned", "Unsigned32", ""},
	{"tUnder", "Unsigned32 (0..100)", ""},
	{"tNamed", "INTEGER { on(1), off(2) }", ""},
	{"tPower", "Tenths", "dBmV"},
	{"tHundreds", "Integer32 (0..20)", "100s of milliseconds"},
	{"tSpan", "TimeTicks", ""},
	{"tAddress", "IpAddress", ""},
	{"tCard", "MacAddress", ""},
	{"tPhys", "PhysAddress", ""},
	{"tDate", "DateAndTime", ""},
	{"tMask", "AgentPortMask", ""},
	{"tReversed", "PortSelect", ""},
	{"tFromZero", "PortSet", ""},
	{"tDLink", "PortList", ""},
	{"tBits", "BITS { portDesc(0), sysName(1), sysDesc(2), sysCap(3) }", ""},
	{"tText", "DisplayString (SIZE (2..32))", ""},
}

func typedService(t *testing.T) (*Service, func(string) ObjectInfo) {
	t.Helper()
	dir, names := corpusCopy(t)
	text := typedMib
	for i, o := range typedObjects {
		units := ""
		if o.units != "" {
			units = " UNITS \"" + o.units + "\""
		}
		text += o.name + " OBJECT-TYPE SYNTAX " + o.syntax + units + " MAX-ACCESS read-write STATUS current DESCRIPTION \"x\" ::= { typed " + strconv.Itoa(i+1) + " }\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "TYPED-MIB"), []byte(text+"END\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewService(dir)
	for _, r := range s.LoadWithDiagnostics(append(names, "TYPED-MIB")).Diagnostics {
		if !r.Success || len(r.Warnings) > 0 {
			t.Fatalf("%+v", r)
		}
	}
	return s, func(name string) ObjectInfo {
		o, err := s.Describe(name)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
}

// A number is sent when its MIB allows it, and a length of time and a list of ports as they are
// said.
func TestANumberIsWithinItsBounds(t *testing.T) {
	_, object := typedService(t)
	for _, c := range []struct{ name, typed, want string }{
		{"tVlan", "4094", "4094"}, {"tVlan", " 1 ", "1"}, {"tVlan", "4095", "!range 1..4094"}, {"tVlan", "0", "!range 1..4094"},
		{"tVlan", "x", "!number "}, {"tVlan", "", "!number "}, {"tVlan", "99999999999", "!number "},
		{"tEither", "0", "0"}, {"tEither", "50", "!range 0, 100..4094"},
		{"tBelow", "-20", "-20"}, {"tBelow", "20", "!range -40..-10"},
		{"tFree", "-5", "-5"}, {"tFree", "4294967295", "!number "},
		{"tUnsigned", "4294967295", "4294967295"}, {"tUnsigned", "-1", "!number "}, {"tUnder", "101", "!range 0..100"},
		{"tNamed", "7", "7"}, // whose names are asked for elsewhere
		{"tPower", "235", "235"}, {"tPower", "23.5", "!number 0.1 dBmV"}, {"tPower", "601", "!range -600..600"},
		{"tSpan", "33000", "33000"}, {"tSpan", "00:05:30", "33000"}, {"tSpan", "1d 0h 5m 30s", "8673000"}, {"tSpan", "5:30", "!span "}, {"tSpan", "-1", "!span "},
		{"tAddress", "192.168.1.1", "192.168.1.1"}, {"tAddress", "192.168.1", "!ipv4 "}, {"tAddress", "fe80::1", "!ipv4 "},
		{"tMask", "ports 1-11, 24", "\xff\xe0\x01"}, {"tMask", "Ports 24,1-8", "\xff\x00\x01"}, {"tMask", "port 9", "\x00\x80"}, {"tMask", "ports none", "\x00"},
		{"tMask", "FF:E0:01", "\xff\xe0\x01"}, {"tMask", "ports 0", "!ports "}, {"tMask", "ports 9-2", "!ports "}, {"tMask", "ports 1-99999", "!ports "}, {"tMask", "ports", "!ports "},
		{"tDLink", "ports 1", "\x80"}, {"tDLink", "ports 1017", "!size 0..127"},
	} {
		sent, err := object(c.name).Typed(c.typed, "")
		got := string(sent.Octets)
		if sent.Octets == nil {
			got = sent.Value
		}
		var no *TypedError
		if errors.As(err, &no) {
			if got = "!" + no.Why + " " + no.Allowed; no.Name != c.name || !strings.Contains(err.Error(), c.name) {
				t.Errorf("%s refused as %v", c.name, err)
			}
		}
		if got != c.want {
			t.Errorf("%s, %q typed: %q, not %q", c.name, c.typed, got, c.want)
		}
	}
}

// Only a set whose first port is the highest bit of its first octet is one of numbered ports: a
// port beside the one that was meant is another cable.
func TestASetOfPortsIsOneByItsNumbering(t *testing.T) {
	s, object := typedService(t)
	for name, is := range map[string]bool{"tMask": true, "tDLink": true, "tReversed": false, "tFromZero": false, "tCard": false,
		"dot1qVlanStaticEgressPorts": true} {
		if _, err := s.Describe(name); err != nil && strings.HasPrefix(name, "dot1q") {
			continue // no bundled MIB has it
		}
		if o := object(name); o.Writing.Ports != is || (o.Form() == FormPorts) != is {
			t.Errorf("%s is a set of ports: %v, %q", name, o.Writing.Ports, o.Form())
		}
	}
	for _, ports := range [][]int{nil, {1}, {1, 2}, {1, 2, 3, 24}, {8, 9, 4096}} {
		b := PortOctets(ports, 3)
		if got := PortsIn(b); !slices.Equal(got, ports) || len(b) < 3 {
			t.Errorf("%v are % x, which are %v", ports, b, got)
		}
		said := "ports " + PortsText(ports)
		if len(ports) == 0 {
			said = "ports none"
		}
		if got, ok := ParsePorts(said); !ok || !slices.Equal(got, ports) {
			t.Errorf("%q is %v", said, got)
		}
	}
	if got := PortsText([]int{1, 2, 4, 5, 6, 9}); got != "1, 2, 4-6, 9" {
		t.Error(got)
	}
}

// What is typed in the unit an object is shown in is the number it counts.
func TestAFigureIsReadBack(t *testing.T) {
	_, object := typedService(t)
	for _, c := range []struct{ name, shown, raw string }{
		{"tPower", "23.5", "235"}, {"tPower", "23,5", "235"}, {"tPower", "23", "230"}, {"tPower", "-0.5", "-5"}, {"tPower", "23.50", "235"},
		{"tPower", "0", "0"}, {"tPower", "-0", "0"}, {"tPower", "007", "70"}, {"tPower", "23.", "230"}, {"tPower", "+1", "10"},
		{"tPower", "23.55", ""}, {"tPower", "1,234.5", ""}, {"tPower", "", ""}, {"tPower", "x", ""},
		{"tHundreds", "500", "5"}, {"tHundreds", "0", "0"}, {"tHundreds", "550", ""}, {"tHundreds", "50", ""}, {"tHundreds", "500.5", ""},
	} {
		w := object(c.name).Writing
		raw, ok := w.Raw(c.shown)
		if raw != c.raw || ok != (c.raw != "") {
			t.Errorf("%s, %q is %q, %v", c.name, c.shown, raw, ok)
		}
		if ok && !w.Scaled() {
			t.Errorf("%s is not scaled", c.name)
		}
	}
	for _, digits := range []string{"235", "-235", "5", "0", "-5", "600"} {
		w := object("tPower").Writing
		shown, _, _ := strings.Cut(w.Figure(digits), " ")
		if back, ok := w.Raw(shown); !ok || back != digits {
			t.Errorf("%s is shown %q, which is %q", digits, shown, back)
		}
	}
	if object("tVlan").Writing.Scaled() {
		t.Error("a VLAN has no unit")
	}
}

// What is being typed is no mistake while it may still become a value.
func TestABeginningIsNoMistake(t *testing.T) {
	_, object := typedService(t)
	for _, c := range []struct{ name, begun, wrong string }{
		{"tVlan", "", "0|4095|9999|-|x|1.5"},
		{"tEither", "1|9|10|99", "50000|5000"},
		{"tBelow", "-|-1|-4", "1|-5000"},
		{"tUnder", "", "-|101"},
		{"tSpan", "0:|00:05|00:05:|1d|1d 2", "x|-1|1:2:3:4"},
		{"tAddress", "1|192.|192.168.1|192.168.1.", "256|192.300|a|1.2.3.4.5|01"},
		{"tCard", "0|00|00:1|00:1B|00:1B:|001B.54|001B54|0x00", "g|00:1B:54:11:3A:B7:00|00::1"},
		{"tPhys", "0|00:|00:1B:54:1", "zz"},
		{"tDate", "2|2027|2027-|2027-01-31|2027-01-31 |2027-01-31 9:05|2027-01-31 09:05:00 +0|2027-01-31 09:05:00 U", "demain|31/01/2027|2027-01-31 09:05:00:00"},
		{"tBits", "p|port|portDesc, s|non", "x|nope, port|,"},
		{"tMask", "p|ports|ports 1-|F|FF:|FF:E", "x|ports x|FF::"},
		{"tText", "a", strings.Repeat("x", 33)},
	} {
		o := object(c.name)
		for _, text := range strings.Split(c.begun, "|") {
			if !o.Begun(text) {
				t.Errorf("%s: %q is taken for a mistake", c.name, text)
			}
		}
		for _, text := range strings.Split(c.wrong, "|") {
			if _, err := o.Typed(text, ""); err == nil {
				t.Errorf("%s takes %q", c.name, text)
			}
			if o.Begun(text) {
				t.Errorf("%s: %q is taken for a beginning", c.name, text)
			}
		}
	}
	for name, form := range map[string]Form{"tNamed": "", "tFree": FormNumber, "tCard": FormCard, "tPhys": FormCard, "tDate": FormDate, "tBits": FormBits,
		"tText": FormText, "tReversed": FormText, "tAddress": FormIPv4, "tSpan": FormSpan, "sysObjectID": ""} {
		if got := object(name).Form(); got != form {
			t.Errorf("%s is a %q", name, got)
		}
	}
	if have, of := object("tCard").SoFar("00:1B:54"); have != 3 || of != 6 {
		t.Error(have, of)
	}
	if have, of := object("tAddress").SoFar("192.168.1"); have != 3 || of != 4 {
		t.Error(have, of)
	}
}
