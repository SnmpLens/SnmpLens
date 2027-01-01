package mib

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"SnmpLens/pkg/textual"
)

// writingMib has an object of each way a value is written.
func writingMib() (text string, at map[string]string) {
	objects := []struct{ name, syntax, units, description string }{
		{"wDate", "DateAndTime", "", "When."},
		{"wCaps", "BITS { other(0), repeater(1), bridge(2), wlanAccessPoint(3), router(4), telephone(5) }", "", "What it does."},
		{"wMac", "PhysAddress", "", "A card."},
		{"wName", "DisplayString", "", "A name."},
		{"wPlain", "OCTET STRING", "", "Octets."},
		{"wInet", "InetAddress", "", "An address."},
		{"wInet4", "InetAddressIPv4", "", "An address."},
		{"wInet6", "InetAddressIPv6", "", "An address."},
		{"wInet6z", "InetAddressIPv6z", "", "An address."},
		{"wVersion", "WVersion", "", "A version."},
		{"wPower", "Integer32", "0.1 dBm", "A signal."},
		{"wVolts", "WHundredths", "volts", "A voltage."},
		{"wBoth", "WTenths", "tenths of a degree Celsius", "A temperature."},
		{"wLoad", "Integer32 (0..100)", "", "The average percentage of time it was busy."},
		{"wMemUsage", "Gauge32", "", "How much of the memory is used, in bytes."},
		{"wCpuUsage", "Gauge32", "", "The processor's use, in percent."},
		{"wCpuUsageFine", "Gauge32", "", "The processor's use, in tenths of a percent."},
		{"wCpuLoad", "Integer32 (0..1000)", "", "The percentage of time it was busy."},
		{"wState", "INTEGER { up(1), down(2) }", "", "A state."},
		{"wCard", "MacAddress", "", "A card."},
		{"wPorts", "PortList", "", "Ports."},
		{"wBridge", "OCTET STRING (SIZE (8))", "", "A bridge."},
		{"wWords", "WWords", "", "Octets by two."},
		{"wCount", "Unsigned32", "", "A number."},
	}
	var b strings.Builder
	b.WriteString(`WRITING-MIB DEFINITIONS ::= BEGIN
IMPORTS
    MODULE-IDENTITY, OBJECT-TYPE, Integer32, Unsigned32, Gauge32, enterprises FROM SNMPv2-SMI
    TEXTUAL-CONVENTION, DateAndTime, PhysAddress, MacAddress, DisplayString FROM SNMPv2-TC
    InetAddress, InetAddressIPv4, InetAddressIPv6, InetAddressIPv6z FROM INET-ADDRESS-MIB;
writing MODULE-IDENTITY
    LAST-UPDATED "202701010000Z" ORGANIZATION "Example" CONTACT-INFO "Example" DESCRIPTION "Ways to write a value."
    ::= { enterprises 99981 }
WVersion ::= TEXTUAL-CONVENTION DISPLAY-HINT "1d.1d-2x" STATUS current DESCRIPTION "1.2-00FF" SYNTAX OCTET STRING (SIZE (4))
WWords ::= TEXTUAL-CONVENTION DISPLAY-HINT "2x:" STATUS current DESCRIPTION "00FF:0102" SYNTAX OCTET STRING
PortList ::= TEXTUAL-CONVENTION STATUS current DESCRIPTION "Eight ports an octet." SYNTAX OCTET STRING
WHundredths ::= TEXTUAL-CONVENTION DISPLAY-HINT "d-2" STATUS current DESCRIPTION "Hundredths" SYNTAX Integer32
WTenths ::= TEXTUAL-CONVENTION DISPLAY-HINT "d-1" STATUS current DESCRIPTION "Tenths" SYNTAX Integer32
`)
	at = map[string]string{}
	for i, o := range objects {
		if o.units != "" {
			o.units = fmt.Sprintf(" UNITS %q", o.units)
		}
		fmt.Fprintf(&b, "%s OBJECT-TYPE SYNTAX %s%s MAX-ACCESS read-only STATUS current DESCRIPTION %q ::= { writing %d }\n", o.name, o.syntax, o.units, o.description, i+1)
		at[o.name] = fmt.Sprintf("1.3.6.1.4.1.99981.%d.0", i+1)
	}
	return b.String() + "END\n", at
}

// writingService has writingMib loaded beside the bundled ones.
func writingService(t *testing.T) (s *Service, at map[string]string) {
	t.Helper()
	dir, names := corpusCopy(t)
	text, at := writingMib()
	if err := os.WriteFile(filepath.Join(dir, "WRITING-MIB"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	s = NewService(dir)
	for _, r := range s.LoadWithDiagnostics(append(names, "WRITING-MIB")).Diagnostics {
		if !r.Success || len(r.Warnings) > 0 {
			t.Fatalf("%+v", r)
		}
	}
	return s, at
}

// written is an object of writingMib, or of a bundled one by its OID.
func written(t *testing.T) func(name string) OidInfo {
	t.Helper()
	s, at := writingService(t)
	return func(name string) OidInfo {
		if oid, ok := at[name]; ok {
			return s.ResolveOid(oid)
		}
		return s.ResolveOid(name)
	}
}

func TestOctetsAreWrittenAsTheirMibSays(t *testing.T) {
	object := written(t)
	const raw = "\x00raw" // written as it was before
	for _, c := range []struct{ name, sent, want string }{
		{"wDate", "\x07\xe6\x0c\x1f\x0c\x00\x00\x00", "2022-12-31 12:00:00"},
		{"wDate", "\x07\xeb\x01\x01\x09\x05\x03\x02+\x01\x00", "2027-01-01 09:05:03.2 +01:00"},
		{"wDate", "\x00\x00\x00\x00\x00\x00\x00\x00", raw},
		{"wDate", "2027-1-1", raw},
		{"1.3.6.1.2.1.25.1.2.0", "\x07\xe6\x0c\x1f\x0c\x00\x00\x00", "2022-12-31 12:00:00"}, // hrSystemDate
		{"wCaps", "\x28", "bridge(2), router(4)"},
		{"wCaps", "\x80", "other(0)"},
		{"wCaps", "\x21\x80", "bridge(2), bit(7), bit(8)"},
		{"wCaps", "\x00", "none"},
		{"wCaps", "", "none"},
		{"wCaps", "\x00\xff\xff", raw}, // too many that the MIB does not name
		{"wMac", "\x00\x1a\x2b\x3c\x4d\x5e", "00:1A:2B:3C:4D:5E"},
		{"wMac", "TRON12", "54:52:4F:4E:31:32"},
		{"wMac", "00:1a:2b:3c:4d:5e", raw}, // an agent that sends the text
		{"wMac", "", raw},
		{"wName", "core-sw-01", "core-sw-01"},
		{"wName", "core-sw-01\x00", "core-sw-01"},
		{"wName", "b\xe2timent 3", "bâtiment 3"},
		{"wName", "\x01\x02", raw},
		{"wPlain", "\x00\x1a", raw},
		{"wPorts", "@\xf0", "40:F0"},
		{"wPorts", "@", "40"},
		{"wPlain", "text", raw},
		{"wInet", "\x0a\x00\x00\x01", "10.0.0.1"},
		{"wInet", "dddd", "100.100.100.100"},
		{"wInet", "\x20\x01\x0d\xb8\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01", "2001:db8::1"},
		{"wInet", "ntp1.example.com", raw}, // sixteen letters
		{"wInet", "\xa9\xfe\x00\x01\x00\x00\x00\x03", "169.254.0.1%3"},
		{"wInet", "\x0a\x00", raw},
		{"wInet4", "\x0a\x00\x00\x01", "10.0.0.1"},
		{"wInet6", "\xfe\x80\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01", "fe80::1"},
		{"wInet6z", "\xfe\x80\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01\x00\x00\x00\x05", "fe80::1%5"},
		{"wVersion", "\x01\x02\x00\xff", "1.2-00FF"},
		{"1.3.6.1.4.1.99999.1", "\x00\x1a", raw}, // of no MIB
	} {
		got, ok := object(c.name).Octets([]byte(c.sent), "none")
		if !ok {
			got = raw
		}
		if got != c.want {
			t.Errorf("%s, sent % x: %q, not %q", c.name, c.sent, got, c.want)
		}
	}
}

func TestFiguresAreMeasuredAsTheirMibSays(t *testing.T) {
	object := written(t)
	for name, want := range map[string]Measure{
		"wPower": {Unit: "dBm", Power: -1}, "wVolts": {Unit: "V", Power: -2}, "wBoth": {Unit: "°C", Power: -1},
		"wLoad": {Unit: "%"}, "wMemUsage": {}, "wCpuUsage": {Unit: "%"}, "wCpuUsageFine": {}, "wCpuLoad": {}, "wState": {}, "wName": {},
		"1.3.6.1.2.1.25.3.3.1.2.1": {Unit: "%"},  // hrProcessorLoad, which has no UNITS
		"1.3.6.1.2.1.25.2.2.0":     {Unit: "kB"}, // hrMemorySize, in KBytes
		"1.3.6.1.2.1.2.2.1.10.1":   {},           // ifInOctets
		"1.3.6.1.2.1.2.2.1.2.1":    {},
	} {
		if got := object(name).Writing.Measure(); got != want {
			t.Errorf("%s is measured %+v, not %+v", name, got, want)
		}
	}
	if got := object("wState").Enum(2); got != "down" {
		t.Errorf("2 is %q", got)
	}
	if got := object("wCaps").Enum(2); got != "" {
		t.Errorf("a figure is named %q after a bit", got)
	}
}

// The units are those vendors write, from the sources of the MIB index.
func TestUnitsAreRead(t *testing.T) {
	for units, want := range map[string]Measure{
		"": {}, "none": {}, "Count": {}, "0": {},
		"seconds": {Unit: "s"}, "Seconds": {Unit: "s"}, "milli-seconds": {Unit: "ms"}, "microseconds": {Unit: "µs"}, "hours": {Unit: "h"},
		"bytes": {Unit: "B"}, "Octets": {Unit: "B"}, "KBytes": {Unit: "kB"}, "kilo bytes": {Unit: "kB"}, "bytes per second": {Unit: "B/s"},
		"bits per second": {Unit: "bit/s"}, "bits/sec": {Unit: "bit/s"}, "Kbps": {Unit: "kbit/s"}, "kilo-bits per second": {Unit: "kbit/s"}, "MHz": {Unit: "MHz"},
		"packets per second": {Unit: "pkt/s"}, "percent": {Unit: "%"}, "percentage (0-100)": {Unit: "%"}, "RPM": {Unit: "rpm"},
		"degrees Celsius": {Unit: "°C"}, "celcius": {Unit: "°C"}, "RMS Volts": {Unit: "V"}, "dbm": {Unit: "dBm"}, "dBm - decibel milliwatts": {Unit: "dBm"},
		"mW": {Unit: "mW"}, "MW": {Unit: "MW"}, "milliwatts": {Unit: "mW"}, "Kb": {Unit: "Kb"}, "M": {Unit: "M"},
		"packets": {Unit: "packets"}, "Packets": {Unit: "packets"}, "SA Payloads": {Unit: "SA payloads"}, "number of connections": {Unit: "connections"}, "ps/nm": {Unit: "ps/nm"},
		"0.1 dbm": {"dBm", -1, false}, ".1 mA": {"mA", -1, false}, "x0.1 dB": {"dB", -1, false}, "0.1 A": {"A", -1, false}, "0.1 Amp-AC-RMS": {"A", -1, false},
		"1/100 dBm": {"dBm", -2, false}, "1/100th of a Second": {"s", -2, false}, "1/10 of a dBm": {"dBm", -1, false}, "dB/10": {"dB", -1, false},
		"centi-seconds": {"s", -2, false}, "tenth dB": {"dB", -1, false}, "TenthdB": {"dB", -1, false}, "tenths of a second": {"s", -1, false},
		"hundredths of a percent": {"%", -2, false}, "0.01 %": {"%", -2, false}, "milli-percent": {"%", -3, false}, "thousandth of a dBm": {"dBm", -3, false},
		"100 bps": {"bit/s", 2, false}, "100s of milliseconds": {"ms", 2, false}, "100ms": {"ms", 2, false}, "1000 packets": {"packets", 3, false}, "1 V": {Unit: "V"},
		"hundredths": {Power: -2}, ".001": {Power: -3}, "Time ticks in 1/100th seconds": {"s", -2, false},
		"500ms": {"500ms", 0, true}, "0.5 dB": {"0.5 dB", 0, true}, "-dBm": {"-dBm", 0, true}, "Voltsx10": {"Voltsx10", 0, true}, "64 Kbits/s": {"64 Kbits/s", 0, true},
		"Number of frames with authentication key failures": {},
	} {
		if got := measureOf(units); got != want {
			t.Errorf("%q is read %+v, not %+v", units, got, want)
		}
	}
}

func TestAFigureIsShiftedByItsDigits(t *testing.T) {
	for _, c := range []struct {
		digits      string
		power       int
		whole, frac string
	}{
		{"-235", -1, "-23", "5"}, {"5", -2, "0", "05"}, {"-5", -1, "-0", "5"}, {"0", -1, "0", "0"}, {"1200", -1, "120", "0"},
		{"12", 2, "1200", ""}, {"0", 2, "0", ""}, {"18446744073709551615", -3, "18446744073709551", "615"}, {"7", 0, "7", ""},
	} {
		if whole, frac := Shift(c.digits, c.power); whole != c.whole || frac != c.frac {
			t.Errorf("%s by %d is %s and %s", c.digits, c.power, whole, frac)
		}
	}
}

// Whatever a vendor writes there is read without a panic, and nothing that is
// written of octets is anything but a text.
func FuzzWriting(f *testing.F) {
	f.Add("1/100 dBm", "1x:", []byte("TRON12"))
	f.Add("x0.1 dB", "2d-1d-1d,1d:1d:1d.1d,1a1d:1d", []byte("\x07\xe6\x0c\x1f\x0c\x00\x00\x00"))
	f.Add("-", "*1d.:", []byte{3, 1, 2, 3})
	f.Fuzz(func(t *testing.T, units, hint string, b []byte) {
		w := Writing{Hint: hint, Units: units}
		if m := readUnits(units); m.Aside && m.Power != 0 {
			t.Errorf("%q is read %+v", units, m)
		}
		if s, ok := (OidInfo{Writing: w}).Octets(b, ""); ok && !textual.Printable([]byte(s)) {
			t.Errorf("% x by %q is written %q", b, hint, s)
		}
	})
}
