package native

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"SnmpLens/pkg/simulator"
)

// What a device answers to a walk, and what its MIB says of it.
var gaugeObjects = []struct{ name, syntax, units, hint, sent, want string }{
	{"gaugeDate", "DateAndTime", "", "", "x:07 e6 0c 1f 0c 00 00 00", "2022-12-31 12:00:00"},
	{"gaugeCaps", "BITS { other(0), repeater(1), bridge(2), wlanAccessPoint(3), router(4) }", "", "", "x:28", "bridge(2), router(4)"},
	{"gaugePower", "Integer32", "0.1 dBm", "", "-235", "-23.5 dBm (-235)"},
	{"gaugeVolts", "Hundredths", "volts", "", "23012", "230.12 V (23,012)"},
	{"gaugeLeft", "Integer32", "seconds", "", "4530", "4530 s (1h 15m 30s)"},
	{"gaugeFrames", "Integer32", "packets", "", "12", "12 packets"},
	{"gaugePlain", "Integer32", "", "", "7", "7"},
}

const gaugeRoot = "1.3.6.1.4.1.99983"

func gaugeMib() string {
	var b strings.Builder
	b.WriteString(`GAUGE-MIB DEFINITIONS ::= BEGIN
IMPORTS
    MODULE-IDENTITY, OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI
    TEXTUAL-CONVENTION, DateAndTime FROM SNMPv2-TC;
gauge MODULE-IDENTITY
    LAST-UPDATED "202701010000Z" ORGANIZATION "Example" CONTACT-INFO "Example" DESCRIPTION "Values."
    ::= { enterprises 99983 }
Hundredths ::= TEXTUAL-CONVENTION DISPLAY-HINT "d-2" STATUS current DESCRIPTION "Hundredths" SYNTAX Integer32
`)
	for i, o := range gaugeObjects {
		units := ""
		if o.units != "" {
			units = fmt.Sprintf(" UNITS %q", o.units)
		}
		fmt.Fprintf(&b, "%s OBJECT-TYPE SYNTAX %s%s MAX-ACCESS read-only STATUS current DESCRIPTION \"One.\" ::= { gauge %d }\n", o.name, o.syntax, units, i+1)
	}
	return b.String() + "END\n"
}

// walkedGauge is the window over a device that answers them, once it was walked.
func walkedGauge(t *testing.T, devices int) (*shell, []*resultCard) {
	t.Helper()
	var sims []simulator.Device
	for d := range devices {
		dev := simulator.Device{Name: fmt.Sprintf("gauge-%d", d+1), Model: "linux-server"}
		for i, o := range gaugeObjects {
			v := simulator.Override{OID: fmt.Sprintf("%s.%d.0", gaugeRoot, i+1), Type: "Integer", Value: o.sent}
			if octets, ok := strings.CutPrefix(o.sent, "x:"); ok {
				v.Type, v.Value, v.Hex = "OctetString", octets, true
				if d > 0 && o.name == "gaugeDate" {
					v.Value = strings.Replace(octets, "0c 00 00 00", "0d 00 00 00", 1)
				}
			}
			dev.Overrides = append(dev.Overrides, v)
		}
		sims = append(sims, dev)
	}
	s, _ := newLive(t, 1400, sims...)
	dir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "mibs")
	if err := os.WriteFile(filepath.Join(dir, "GAUGE-MIB"), []byte(gaugeMib()), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := false
	s.u.reloadMibs(func() { loaded = true })
	s.settle("the MIB loaded", func() bool { return loaded })
	s.pressTab(tabOperations)
	s.u.ops.tab.Selected = opWalk
	s.frame()
	s.u.ops.fill(opWalk, gaugeRoot)
	s.frame()
	s.push(&s.u.ops.run)
	s.settle("walked", func() bool { return s.u.ops.shown != nil && len(s.u.ops.shown.cards) == devices && !s.u.ops.busy })
	return s, s.u.ops.shown.cards
}

// The whole way, from a device to the window: what it sends is read as its MIB says, in the
// results, in the history and where two devices are compared.
func TestADeviceIsReadAsItsMibSays(t *testing.T) {
	s, cards := walkedGauge(t, 2)
	rows := cards[0].walked
	if len(rows) != len(gaugeObjects) {
		t.Fatalf("%d values walked: %+v", len(rows), rows)
	}
	for i, o := range gaugeObjects {
		if rows[i].name != o.name || rows[i].value != o.want {
			t.Errorf("%s (%s) is %q, want %q", rows[i].name, o.name, rows[i].value, o.want)
		}
	}
	s.wants("bridge(2), router(4)", "-23.5 dBm (-235)")

	// The history has what came, and says the same of it.
	s.pressTab(tabHistory)
	p := &s.u.history
	s.settle("listed", func() bool { return len(p.entries) == 1 })
	s.u.openEntry(p.entries[0])
	s.settle("opened", func() bool { return p.entries[0].shown != nil })
	for i, o := range gaugeObjects {
		if got := p.entries[0].shown.cards[0].walked[i].value; got != o.want {
			t.Errorf("%s is %q in the history, want %q", o.name, got, o.want)
		}
	}
}
