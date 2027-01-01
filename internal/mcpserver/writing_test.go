package mcpserver

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// An agent is given what a value means beside what was sent, and a number to count with
// stays one.
func TestWhatAnAgentIsGivenOfAValue(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../mibs")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SAID-MIB"), []byte(`SAID-MIB DEFINITIONS ::= BEGIN
IMPORTS
    MODULE-IDENTITY, OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI
    TEXTUAL-CONVENTION, DateAndTime FROM SNMPv2-TC;
said MODULE-IDENTITY
    LAST-UPDATED "202701010000Z" ORGANIZATION "Example" CONTACT-INFO "Example" DESCRIPTION "Values."
    ::= { enterprises 99982 }
Hundredths ::= TEXTUAL-CONVENTION DISPLAY-HINT "d-2" STATUS current DESCRIPTION "Hundredths" SYNTAX Integer32
saidDate OBJECT-TYPE SYNTAX DateAndTime MAX-ACCESS read-only STATUS current DESCRIPTION "When." ::= { said 1 }
saidCaps OBJECT-TYPE SYNTAX BITS { other(0), bridge(2), router(4) } MAX-ACCESS read-only STATUS current DESCRIPTION "What." ::= { said 2 }
saidPower OBJECT-TYPE SYNTAX Integer32 UNITS "0.1 dBm" MAX-ACCESS read-only STATUS current DESCRIPTION "A signal." ::= { said 3 }
saidVolts OBJECT-TYPE SYNTAX Hundredths UNITS "volts" MAX-ACCESS read-only STATUS current DESCRIPTION "A voltage." ::= { said 4 }
saidLoad OBJECT-TYPE SYNTAX Integer32 (0..100) MAX-ACCESS read-only STATUS current DESCRIPTION "The percentage of time it was busy." ::= { said 5 }
saidTimer OBJECT-TYPE SYNTAX Integer32 UNITS "seconds" MAX-ACCESS read-only STATUS current DESCRIPTION "A timer." ::= { said 6 }
END
`), 0o600); err != nil {
		t.Fatal(err)
	}
	mibs := mib.NewService(dir)
	for _, r := range mibs.LoadWithDiagnostics([]string{"SNMPv2-SMI", "SNMPv2-TC", "SNMPv2-CONF", "SAID-MIB"}).Diagnostics {
		if !r.Success || len(r.Warnings) > 0 {
			t.Fatalf("%+v", r)
		}
	}
	read := func(object string, typ gosnmp.Asn1BER, v any) *snmp.Result {
		return snmp.ResultOf(gosnmp.SnmpPDU{Name: ".1.3.6.1.4.1.99982." + object + ".0", Type: typ, Value: v})
	}
	for _, c := range []struct {
		r                 *snmp.Result
		text, units, cell string
	}{
		{read("1", gosnmp.OctetString, []byte{0x07, 0xe6, 12, 31, 12, 0, 0, 0}), "2022-12-31 12:00:00", "", "2022-12-31 12:00:00"},
		{read("2", gosnmp.OctetString, []byte{0x28}), "bridge(2), router(4)", "", "bridge(2), router(4)"},
		{read("2", gosnmp.OctetString, []byte{0}), "none", "", "none"},
		{read("3", gosnmp.Integer, -235), "-23.5 dBm", "0.1 dBm", "-235"},
		{read("4", gosnmp.Integer, 23012), "230.12 V", "0.01 volts", "23012"},
		{read("5", gosnmp.Integer, 42), "", "percent", "42"},
		{read("6", gosnmp.Integer, 45), "", "seconds", "45"},
	} {
		v := shown(mibs, c.r)
		if v.Text != c.text || v.Units != c.units || fmt.Sprint(v.said()) != c.cell {
			t.Errorf("%s: %q in %q, in a row %v; want %q in %q, %s", v.Name, v.Text, v.Units, v.said(), c.text, c.units, c.cell)
		}
	}

	// A question about what a set of bits has finds each of them, by name or by number.
	cell := cellOf(mibs, read("2", gosnmp.OctetString, []byte{0x28}))
	for want, is := range map[string]bool{"bridge": true, "Router": true, "4": true, "router(4)": true, "bridge(2), router(4)": true, "other": false, "0": false} {
		if matches(cell, want) != is {
			t.Errorf("%v is said to match %q: %v", cell, want, !is)
		}
	}
}

// The date of a device, read by its name over the wire.
func testTheDateOfADeviceIsRead(t *testing.T, b *bench) {
	var got getOut
	b.must("snmp_get", map[string]any{"target": b.linux.Target(), "oids": []string{"hrSystemDate"}}, &got)
	if v := got.Values[0]; !regexp.MustCompile(`^20\d\d-\d\d-\d\d \d\d:\d\d:\d\d`).MatchString(v.Text) {
		t.Errorf("hrSystemDate: %+v", v)
	}
	// In a table too, where a person would read a row.
	var table tableOut
	b.must("snmp_table", map[string]any{"target": b.linux.Target(), "table": "hrSWInstalledTable", "columns": []string{"hrSWInstalledDate"}, "limit": 2}, &table)
	if len(table.Rows) == 0 || !strings.HasPrefix(fmt.Sprint(table.Rows[0].Cells["hrSWInstalledDate"]), "20") {
		t.Errorf("hrSWInstalledDate: %+v", table.Rows)
	}
}

func TestTheDateOfADeviceIsRead(t *testing.T) { onBoth(t, testTheDateOfADeviceIsRead) }
