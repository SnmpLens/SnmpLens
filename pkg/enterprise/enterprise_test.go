package enterprise

import (
	"regexp"
	"strings"
	"testing"
)

// The table is the registry as tools/enterprises.mjs wrote it, and a lookup
// trusts its shape: numbers in order, one line each, a name on every line.
func TestTheTableIsTheRegistryReduced(t *testing.T) {
	tab := parse(data)
	if len(tab.nums) < 60000 {
		t.Fatalf("%d numbers: the registry had 67 987 on 2026-12-07, a table this short is not it", len(tab.nums))
	}
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`).MatchString(tab.updated) {
		t.Errorf("last updated %q, want the registry's date", tab.updated)
	}
	lines := 0
	for line := range strings.Lines(data) {
		if !strings.HasPrefix(line, "#") {
			lines++
		}
	}
	if lines != len(tab.nums) {
		t.Errorf("%d lines read as %d numbers: a line the parser skips is an organisation never named", lines, len(tab.nums))
	}
	// An address as the registry writes it, with & for @: the table names
	// organisations, never the people the registry lists as their contact.
	address := regexp.MustCompile(`[^\s&]+&[^\s&]+\.[A-Za-z]{2,}`)
	for i, n := range tab.nums {
		if i > 0 && n <= tab.nums[i-1] {
			t.Fatalf("%d after %d: the numbers must be in order for the binary search", n, tab.nums[i-1])
		}
		name := tab.names[i]
		if strings.TrimSpace(name) != name || strings.ContainsAny(name, "\t\r\n") {
			t.Errorf("%d: %q is not one clean line", n, name)
		}
		if address.MatchString(name) {
			t.Errorf("%d: %q carries an e-mail address", n, name)
		}
		if strings.EqualFold(name, "reserved") || strings.EqualFold(name, "unassigned") {
			t.Errorf("%d: %q is the registry saying nobody holds the number", n, name)
		}
	}
}

func TestNames(t *testing.T) {
	for n, want := range map[uint32]string{
		9:     "ciscoSystems",
		2636:  "Juniper Networks, Inc.",
		8072:  "net-snmp",
		14988: "MikroTik",
	} {
		if got := Name(n); got != want {
			t.Errorf("Name(%d) = %q, want %q", n, got, want)
		}
	}
	// 0 is reserved, and nothing is past the last number assigned.
	for _, n := range []uint32{0, 4294967295} {
		if got := Name(n); got != "" {
			t.Errorf("Name(%d) = %q, want none", n, got)
		}
	}
}

func TestOf(t *testing.T) {
	for _, c := range []struct {
		oid  string
		n    uint32
		name string
	}{
		{"1.3.6.1.4.1.9.1.2068", 9, "ciscoSystems"},
		{".1.3.6.1.4.1.9.1.2068", 9, "ciscoSystems"},
		{"1.3.6.1.4.1.2636", 2636, "Juniper Networks, Inc."},
		{"1.3.6.1.4.1.8072.3.2.10", 8072, "net-snmp"},
	} {
		n, name, ok := Of(c.oid)
		if !ok || n != c.n || name != c.name {
			t.Errorf("Of(%q) = %d, %q, %v; want %d, %q", c.oid, n, name, ok, c.n, c.name)
		}
	}
	for _, oid := range []string{
		"", "1.3.6.1.4.1", "1.3.6.1.4.1.", ".1.3.6.1.4.1", // enterprises itself
		"1.3.6.1.2.1.1.2.0",         // mib-2
		"1.3.6.1.4.10.9",            // not enterprises, though it starts alike
		"1.3.6.1.4.1.0.5",           // reserved
		"1.3.6.1.4.1.99999999999.1", // past 32 bits
		"1.3.6.1.4.1.-9", "1.3.6.1.4.1.9x", "iso.3.6.1.4.1.9",
	} {
		if n, name, ok := Of(oid); ok {
			t.Errorf("Of(%q) = %d, %q; want none", oid, n, name)
		}
	}
	if Vendor("1.3.6.1.4.1.14988.1") != "MikroTik" || Vendor("1.3.6.1.2.1") != "" {
		t.Error("Vendor is Of's name")
	}
}

// A line with a carriage return — the file checked out on Windows by a git
// that converts — reads the same.
func TestParseReadsCRLF(t *testing.T) {
	tab := parse("# last updated 2026-12-07\r\n9\tciscoSystems\r\n11\tHewlett-Packard\r\n")
	if tab.updated != "2026-12-07" || len(tab.nums) != 2 || tab.names[1] != "Hewlett-Packard" {
		t.Errorf("parse with CRLF = %+v", tab)
	}
}

func BenchmarkFirstLookup(b *testing.B) {
	for b.Loop() {
		parse(data)
	}
}
