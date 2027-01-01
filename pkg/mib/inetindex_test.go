package mib

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	gm "github.com/gosnmp/gomib/mib"
)

const (
	ipAddressTable       = "1.3.6.1.2.1.4.34"
	ipAddressPrefixTable = "1.3.6.1.2.1.4.32"
	ipNetToPhysicalTable = "1.3.6.1.2.1.4.35"
)

// shownOf is what the parts of a row's index are shown as.
func shownOf(d DecodedIndex) []string {
	out := make([]string, len(d.Parts))
	for i, p := range d.Parts {
		out[i] = p.Display
	}
	return out
}

// An address in an index is what the InetAddressType before it says, and what is shown of a row
// names that row when it is typed: 192.168.1.1 was shown c0:a8:01:01, and typed it was the
// eleven letters it is written with, another row.
func TestAnAddressInAnIndexReadsBothWays(t *testing.T) {
	eachBundledEngine(t, func(t *testing.T, s tableEngine) {
		for _, c := range []struct {
			table, instance string
			shown           []string
			typed           [][]string
		}{
			{ipAddressTable, "1.4.192.168.1.1", []string{"ipv4(1)", "192.168.1.1"},
				[][]string{{"ipv4", "192.168.1.1"}, {"1", " 192.168.1.1 "}, {"ipv4", "c0:a8:01:01"}}},
			{ipAddressTable, "2.16.32.1.13.184.0.0.0.0.0.0.0.0.0.0.0.5", []string{"ipv6(2)", "2001:db8::5"},
				[][]string{{"ipv6", "2001:0DB8:0:0::5"}, {"ipv6", "20:01:0d:b8:00:00:00:00:00:00:00:00:00:00:00:05"}}},
			{ipAddressTable, "3.8.169.254.0.1.0.0.0.3", []string{"ipv4z(3)", "169.254.0.1%3"},
				[][]string{{"ipv4z", "a9:fe:00:01:00:00:00:03"}}},
			{ipAddressTable, "4.20.254.128.0.0.0.0.0.0.0.0.0.0.0.0.0.1.255.255.255.255", []string{"ipv6z(4)", "fe80::1%4294967295"}, nil},
			{ipAddressTable, "16.9.115.119.46.108.111.99.97.108.49", []string{"dns(16)", "sw.local1"}, [][]string{{"dns", "sw.local1"}}},
			// Nothing says what the octets of these are: they stay a text, or hexadecimal.
			{ipAddressTable, "0.0", []string{"unknown(0)", ""}, [][]string{{"unknown", ""}, {"0", ""}}},
			{ipAddressTable, "0.4.192.168.1.1", []string{"unknown(0)", "c0:a8:01:01"}, nil},
			{ipAddressTable, "7.4.192.168.1.1", []string{"unknown(7)", "c0:a8:01:01"}, [][]string{{"7", "c0:a8:01:01"}}},
			// Parts before the two, and after.
			{ipAddressPrefixTable, "3.1.4.10.1.0.0.16", []string{"3", "ipv4(1)", "10.1.0.0", "16"}, nil},
			{ipAddressPrefixTable, "3.2.16.32.1.13.184.0.0.0.0.0.0.0.0.0.0.0.0.64", []string{"3", "ipv6(2)", "2001:db8::", "64"}, nil},
			{ipNetToPhysicalTable, "12.1.4.10.1.0.9", []string{"12", "ipv4(1)", "10.1.0.9"}, [][]string{{"12", "ipv4", "10.1.0.9"}}},
		} {
			d := s.DecodeIndexes(c.table, []string{c.instance})[0]
			if d.Error != "" || !slices.Equal(shownOf(d), c.shown) {
				t.Errorf("%s is shown as %q (%s), want %q", c.instance, shownOf(d), d.Error, c.shown)
			}
			for _, typed := range append(c.typed, c.shown) {
				if got, err := s.EncodeIndex(c.table, typed); err != nil || got != c.instance {
					t.Errorf("%q names the row %q (%v), want %s", typed, got, err, c.instance)
				}
			}
		}
	})
}

// A type and an address that are not each other's name no row.
func TestAnAddressOfAnotherTypeIsRefused(t *testing.T) {
	eachBundledEngine(t, func(t *testing.T, s tableEngine) {
		for _, typed := range [][]string{
			{"ipv4", "2001:db8::5"}, {"ipv4", "192.168.1.1%3"}, {"ipv4", "192.168.1"}, {"ipv4", "router"}, {"ipv4", ""},
			{"ipv4", "c0:a8:01"}, {"ipv6", "192.168.1.1"}, {"ipv6", "fe80::1%3"}, {"ipv4z", "169.254.0.1"},
			{"ipv4z", "169.254.0.1%eth0"}, {"ipv6z", "fe80::1"}, {"ipv6z", "fe80::1%4294967296"}, {"ipv6z", "fe80::1%-1"},
			{"dns", "192.168.1.1"}, {"dns", ""}, {"dns", "two words"}, {"dns", strings.Repeat("a", 256)}, {"unknown", "192.168.1.1"},
			// The type itself: a name and a number that are not one value, and none of them.
			{"ipv4(2)", "192.168.1.1"}, {"ipv4(7)", "192.168.1.1"}, {"unknown(1)", "192.168.1.1"}, {"ipv4(1", "192.168.1.1"},
			{"ipv5", "192.168.1.1"}, {"(1)", "192.168.1.1"}, {"4294967297", "192.168.1.1"}, {"unknown(4294967297)", "192.168.1.1"},
		} {
			if got, err := s.EncodeIndex(ipAddressTable, typed); err == nil {
				t.Errorf("%q named the row %s", typed, got)
			}
		}
		for _, instance := range []string{
			"1.16.32.1.13.184.0.0.0.0.0.0.0.0.0.0.0.5", "2.4.192.168.1.1", "3.4.169.254.0.1", "1.0", "16.0",
			"1.4.192.168.1.300", "1.4.192.168.1", "1.4.192.168.1.1.1", "1.4294967295.1", "1", "",
		} {
			if d := s.DecodeIndexes(ipAddressTable, []string{instance})[0]; d.Error == "" || d.Raw != instance {
				t.Errorf("%q is read as %+v", instance, d)
			}
		}
	})
}

// One type may be that of two addresses, with other parts between, and some tables give none:
// what an address is then is told by how long it is.
func TestATypeIsThatOfTheAddressesAfterIt(t *testing.T) {
	table := func(name string, number, index string) string {
		return strings.NewReplacer("foo", name, "Foo", strings.ToUpper(name[:1])+name[1:], "NUMBER", number, "PARTS", index).Replace(`
fooTable OBJECT-TYPE SYNTAX SEQUENCE OF FooEntry MAX-ACCESS not-accessible STATUS current DESCRIPTION "" ::= { enterprises NUMBER }
fooEntry OBJECT-TYPE SYNTAX FooEntry MAX-ACCESS not-accessible STATUS current DESCRIPTION "" INDEX { PARTS } ::= { fooTable 1 }
FooEntry ::= SEQUENCE { fooNo Integer32 }
fooNo OBJECT-TYPE SYNTAX Integer32 MAX-ACCESS read-only STATUS current DESCRIPTION "" ::= { fooEntry 9 }
`)
	}
	s := gomibTables{gomibWithBundled(t, map[string]string{"GROUP-MIB": `GROUP-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI InetAddress, InetAddressType FROM INET-ADDRESS-MIB;
` + table("pairs", "90001", "groupType, group, vlan, source") + table("alone", "90002", "vlan, group") + `
parts OBJECT IDENTIFIER ::= { enterprises 90003 }
groupType OBJECT-TYPE SYNTAX InetAddressType MAX-ACCESS not-accessible STATUS current DESCRIPTION "" ::= { parts 1 }
group OBJECT-TYPE SYNTAX InetAddress MAX-ACCESS not-accessible STATUS current DESCRIPTION "" ::= { parts 2 }
vlan OBJECT-TYPE SYNTAX Integer32 MAX-ACCESS not-accessible STATUS current DESCRIPTION "" ::= { parts 3 }
source OBJECT-TYPE SYNTAX InetAddress (SIZE (1..48)) MAX-ACCESS not-accessible STATUS current DESCRIPTION "" ::= { parts 4 }
END
`})}
	for _, c := range []struct {
		table, instance string
		shown           []string
	}{
		{"1.3.6.1.4.1.90001", "1.4.239.0.0.1.20.4.10.0.0.9", []string{"ipv4(1)", "239.0.0.1", "20", "10.0.0.9"}},
		{"1.3.6.1.4.1.90002", "20.4.10.0.0.9", []string{"20", "10.0.0.9"}},
		{"1.3.6.1.4.1.90002", "20.6.0.27.68.17.58.183", []string{"20", "00:1b:44:11:3a:b7"}},
		{"1.3.6.1.4.1.90002", "20.5.99.111.114.101.49", []string{"20", "core1"}},
	} {
		d := s.DecodeIndexes(c.table, []string{c.instance})[0]
		if d.Error != "" || !slices.Equal(shownOf(d), c.shown) {
			t.Errorf("%s is shown as %q (%s), want %q", c.instance, shownOf(d), d.Error, c.shown)
		}
		if got, err := s.EncodeIndex(c.table, c.shown); err != nil || got != c.instance {
			t.Errorf("%q names the row %q (%v), want %s", c.shown, got, err, c.instance)
		}
	}
	if got, err := s.EncodeIndex("1.3.6.1.4.1.90001", []string{"ipv4", "239.0.0.1", "20", "fe80::1"}); err == nil {
		t.Errorf("a source of another type than its group named the row %s", got)
	}
}

// Every table of the bundled MIBs names its rows by what it shows of them, whatever they are
// indexed on.
func TestEveryBundledIndexReadsBothWays(t *testing.T) {
	m := bundledGomibMib(t)
	s := gomibTables{m}
	tables := 0
	for _, o := range m.Tables() {
		row := o.Entry()
		if row == nil || len(row.EffectiveIndexes()) == 0 {
			continue
		}
		for _, octets := range []string{"Gi1/0/1", "\x00\x1b\x44\x11\x3a\xb7"} {
			for _, kind := range []string{"1.4.10.1.0.9", "2.16.254.128.0.0.0.0.0.0.0.0.0.0.0.0.0.1", "16.3.115.119.49"} {
				instance := instanceOf(m, row, octets, kind)
				d := s.DecodeIndexes(o.OID().String(), []string{instance})[0]
				if d.Error != "" {
					t.Errorf("%s, %s: %s", o.Name(), instance, d.Error)
					continue
				}
				if got, err := s.EncodeIndex(o.OID().String(), shownOf(d)); err != nil || got != instance {
					t.Errorf("%s: %s is shown as %q, which names %q (%v)", o.Name(), instance, shownOf(d), got, err)
				}
			}
		}
		tables++
	}
	if tables < 30 {
		t.Errorf("only %d tables", tables)
	}
}

// instanceOf is a row of a table: octets for what is indexed on a string, kind for an
// InetAddressType and its address.
func instanceOf(m *gm.Mib, row *gm.Object, octets, kind string) string {
	typed, address, _ := strings.Cut(kind, ".")
	var parts []string
	for i, e := range row.EffectiveIndexes() {
		t := gomibIndexTypeOf(m, e)
		length := func(n string) {
			if t.fixed < 0 && !e.Implied {
				parts = append(parts, n)
			}
		}
		switch {
		case t.known && t.name == "InetAddressType":
			parts = append(parts, typed)
		case t.known && t.name == "InetAddress":
			parts = append(parts, address)
		case t.base == gm.BaseIPAddress:
			parts = append(parts, "10.0.0.9")
		case t.base == gm.BaseObjectIdentifier:
			length("3")
			parts = append(parts, "1.3.6")
		case t.base == gm.BaseOctetString:
			b := []byte(octets)
			if t.fixed >= 0 {
				b = []byte(strings.Repeat(octets, t.fixed))[:t.fixed]
			}
			length(strconv.Itoa(len(b)))
			for _, c := range b {
				parts = append(parts, strconv.Itoa(int(c)))
			}
		default:
			parts = append(parts, strconv.Itoa(i+1))
		}
	}
	return strings.Join(parts, ".")
}
