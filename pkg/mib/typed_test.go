package mib

import (
	"errors"
	"strings"
	"testing"
)

// What is typed for an object is sent as the octets a person means, or not at all.
func TestAValueTypedIsReadAsItsMibSays(t *testing.T) {
	s, at := writingService(t)
	object := func(name string) ObjectInfo {
		oid := name
		if known, ok := at[name]; ok {
			oid = known
		}
		o, err := s.Describe(oid)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	const mac = "\x00\x11\x22\x33\x44\x55"
	for _, c := range []struct {
		name, typed string
		as          Reading
		want        string // the octets, or why there are none after a "!"
	}{
		{"wCard", "00:11:22:33:44:55", "", mac},
		{"wCard", "00-11-22-33-44-55", "", mac},
		{"wCard", "00 11 22 33 44 55", "", mac},
		{"wCard", "0011.2233.4455", "", mac},
		{"wCard", "001122334455", "", mac},
		{"wCard", "0x001122334455", "", mac},
		{"wCard", "aa:bb:cc:dd:ee:ff", "", "\xaa\xbb\xcc\xdd\xee\xff"},
		{"wCard", "00:11:22:33:44", "", "!size"},
		{"wCard", "00:11:22:33:44:55:66", "", "!size"},
		{"wCard", "", "", "!size"},
		{"wCard", "0:11:22:33:44:55", "", "!octets"},
		{"wCard", "00:11-22:33:44:55", "", "!octets"},
		{"wCard", "00:11:22:33:44:5g", "", "!octets"},
		{"wCard", "00:11:22:33:44:55:", "", "!octets"},
		{"1.3.6.1.2.1.4.22.1.2.3.10.0.0.254", "00:1A:2B:3C:4D:5E", "", "\x00\x1a\x2b\x3c\x4d\x5e"}, // ipNetToMediaPhysAddress
		{"wMac", "1234", "", "\x12\x34"},
		{"wMac", "", "", ""},

		{"wDate", "2027-01-01 09:05:03.2 +01:00", "", "\x07\xeb\x01\x01\x09\x05\x03\x02+\x01\x00"},
		{"wDate", "2027-01-01 09:05:03 UTC", "", "\x07\xeb\x01\x01\x09\x05\x03\x00+\x00\x00"},
		{"wDate", "2027-1-1,12:0:0.0", "", "\x07\xeb\x01\x01\x0c\x00\x00\x00"},
		{"wDate", "1992-5-26,13:30:15.0,-4:0", "", "\x07\xc8\x05\x1a\x0d\x1e\x0f\x00-\x04\x00"},
		{"wDate", "00:00:00:00:00:00:00:00", "", "\x00\x00\x00\x00\x00\x00\x00\x00"},
		{"wDate", "2027-02-30 09:05:03", "", "!date"},
		{"wDate", "tomorrow", "", "!date"},

		{"wInet", "192.168.1.1", "", "\xc0\xa8\x01\x01"},
		{"wInet", "2001:db8::1", "", "\x20\x01\x0d\xb8\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01"},
		{"wInet", "169.254.0.1%3", "", "\xa9\xfe\x00\x01\x00\x00\x00\x03"},
		{"wInet", "ntp1.example.com", "", "ntp1.example.com"},
		{"wInet", "192.168.1", "", "!address"},
		{"wInet", "1234", "", "!address"},
		{"wInet4", "10.0.0.1", "", "\x0a\x00\x00\x01"},
		{"wInet4", "10.0.0.256", "", "!hint"},
		{"wInet4", "10.0.0", "", "!size"},
		{"wInet6", "fe80::1", "", "\xfe\x80\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01"},
		{"wInet6", "10.0.0.1", "", "!address"},
		{"wInet6z", "fe80::1%5", "", "\xfe\x80\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01\x00\x00\x00\x05"},
		{"wInet6z", "fe80::1%eth0", "", "!address"},

		{"wCaps", "bridge(2), router(4)", "", "\x28"},
		{"wCaps", "bridge router", "", "\x28"},
		{"wCaps", "bridge(2), bit(7), bit(8)", "", "\x21\x80"},
		{"wCaps", "none", "", "\x00"},
		{"wCaps", "bridge(3)", "", "!bits"},
		{"wCaps", "switch", "", "!bits"},
		{"wCaps", "", "", "!bits"},

		{"wPorts", "FF:F0", "", "\xff\xf0"},
		{"wPorts", "40", "", "@"},
		{"wPorts", "1-8", "", "!octets"},
		{"wWords", "00FF:0102", "", "\x00\xff\x01\x02"},
		{"wWords", "00:FF:01", "", "\x00\xff\x01"},
		{"wWords", "ports", "", "!octets"},
		{"wVersion", "1.2-00FF", "", "\x01\x02\x00\xff"},
		{"wVersion", "1.2", "", "!size"},
		{"wVersion", "one", "", "!hint"},

		{"wName", "00:11:22:33:44:55", "", "00:11:22:33:44:55"},
		{"wName", " 1234 ", "", " 1234 "},
		{"wName", strings.Repeat("x", 256), "", "!size"},
		{"wName", "00:11", AsHex, "\x00\x11"},
		{"wPlain", "core", "", "core"},
		{"wPlain", "12345678", "", "12345678"},
		{"wPlain", "1234.5678", "", "1234.5678"},
		{"wPlain", "AB:CD", "", "!twoWays"},
		{"wPlain", "0x0A", "", "!twoWays"},
		{"wPlain", "AB:CD", AsText, "AB:CD"},
		{"wPlain", "AB:CD", AsHex, "\xab\xcd"},
		{"wPlain", "AB:C", AsHex, "!octets"},
		{"wBridge", "80:00:00:1A:2B:3C:4D:5E", "", "\x80\x00\x00\x1a\x2b\x3c\x4d\x5e"}, // 23 letters it has no room for
		{"wBridge", "8000001A2B3C4D5E", "", "\x80\x00\x00\x1a\x2b\x3c\x4d\x5e"},
		{"wBridge", "00:11:22", "", "!twoWays"}, // eight letters, or an identifier cut short
		{"wBridge", "core-sw1", "", "core-sw1"},
		{"wBridge", "80:00", "", "!size"},
	} {
		sent, err := object(c.name).Typed(c.typed, c.as)
		got := string(sent.Octets)
		if sent.Octets == nil {
			got = sent.Value
		}
		var no *TypedError
		if errors.As(err, &no) {
			got = "!" + no.Why
			if no.Name == "" || no.Text != c.typed || !strings.Contains(err.Error(), no.Name) {
				t.Errorf("%s, %q refused as %+v", c.name, c.typed, no)
			}
		} else if sent.Type != "OctetString" {
			t.Errorf("%s is sent as %q", c.name, sent.Type)
		}
		if got != c.want {
			t.Errorf("%s, %q typed (%s): % x, not % x (%v)", c.name, c.typed, c.as, got, c.want, err)
		}
	}
	if sent, err := object("wCount").Typed(" 10 ", ""); err != nil || sent.Type != "Gauge32" || sent.Value != "10" || sent.Octets != nil {
		t.Errorf("an Unsigned32: %+v, %v", sent, err)
	}
}

// Whatever its MIB says how to write can be typed back.
func TestWhatIsShownCanBeTypedBack(t *testing.T) {
	s, at := writingService(t)
	for name, sent := range map[string][]string{
		"wDate": {"\x07\xe6\x0c\x1f\x0c\x00\x00\x00", "\x07\xeb\x01\x01\x09\x05\x03\x02-\x05\x1e"}, "wCaps": {"\x28", "\x21\x80", "\x00"},
		"wMac": {"\x00\x1a\x2b", "T", "TRON12"}, "wCard": {"abcdef"}, "wPorts": {"@", "\x00\x00\xff"}, "wWords": {"\x01\x02\x03", "abcd"},
		"wInet": {"dddd", "\xa9\xfe\x00\x01\x00\x00\x00\x03"}, "wInet4": {"\x0a\x00\x00\x01"}, "wInet6": {strings.Repeat("\x00", 10) + "\xff\xff\x0a\x00\x00\x01"},
		"wInet6z": {"\xfe\x80" + strings.Repeat("\x00", 13) + "\x01\x00\x00\x00\x05"}, "wVersion": {"\x01\x02\x00\xff"}, "wName": {"AB:CD"},
	} {
		o, err := s.Describe(at[name])
		if err != nil {
			t.Fatal(err)
		}
		for _, octets := range sent {
			shown, ok := s.ResolveOid(at[name]).Octets([]byte(octets), "none")
			if !ok {
				t.Errorf("%s does not say how % x is written", name, octets)
			}
			back, err := o.Typed(shown, "")
			if got := string(back.Octets); err != nil || got != octets && (back.Octets != nil || back.Value != octets) {
				t.Errorf("%s: % x is shown %q, which is sent as % x (%v)", name, octets, shown, got, err)
			}
		}
	}
}
