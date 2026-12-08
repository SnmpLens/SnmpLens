// Package enterprise names the organisation an OID under enterprises
// (1.3.6.1.4.1) belongs to, from IANA's registry of Private Enterprise Numbers.
//
// The arc after enterprises is a number IANA assigned to one organisation, and
// every object a vendor defines hangs under it: 1.3.6.1.4.1.9 is Cisco's,
// 1.3.6.1.4.1.2636 Juniper's. A sysObjectID says a device's vendor that way,
// and so does any OID of a MIB nobody loaded. The registry gives the number a
// name without loading anything.
//
// enterprises.tsv is the registry reduced to the number and the organisation,
// written by tools/enterprises.mjs and embedded whole (about 1.9 MB of text, a
// third of that in a compressed download): kept as text so that an update is a
// diff somebody can read. It is parsed once, on the first lookup.
package enterprise

import (
	_ "embed"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Prefix is enterprises: the arc after it is the enterprise's number.
const Prefix = "1.3.6.1.4.1"

//go:embed enterprises.tsv
var data string

type table struct {
	nums    []uint32
	names   []string
	updated string
}

var load = sync.OnceValue(func() table { return parse(data) })

// parse reads the table. The names are substrings of the embedded text, so
// they cost no copy; the numbers are in order, which the test holds, so a
// lookup is a binary search.
func parse(text string) table {
	lines := strings.Count(text, "\n")
	t := table{nums: make([]uint32, 0, lines), names: make([]string, 0, lines)}
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		if date, ok := strings.CutPrefix(line, "# last updated "); ok {
			t.updated = date
			continue
		}
		if line == "" || line[0] == '#' {
			continue
		}
		num, name, ok := strings.Cut(line, "\t")
		n, err := strconv.ParseUint(num, 10, 32)
		if !ok || err != nil || name == "" {
			continue
		}
		t.nums = append(t.nums, uint32(n))
		t.names = append(t.names, name)
	}
	return t
}

// Name is the organisation IANA assigned number n to, or "" when the registry
// names none: a number reserved, unassigned, or past the last one it lists.
func Name(n uint32) string {
	t := load()
	if i, ok := slices.BinarySearch(t.nums, n); ok {
		return t.names[i]
	}
	return ""
}

// Of reads the enterprise an OID belongs to: the number after enterprises and
// the organisation IANA assigned it to. With or without a leading dot. Not ok
// for an OID outside enterprises, for enterprises itself, and for a number the
// registry does not name.
func Of(oid string) (n uint32, name string, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimPrefix(oid, "."), Prefix+".")
	if !found {
		return 0, "", false
	}
	arc, _, _ := strings.Cut(rest, ".")
	v, err := strconv.ParseUint(arc, 10, 32)
	if err != nil {
		return 0, "", false
	}
	if name = Name(uint32(v)); name == "" {
		return 0, "", false
	}
	return uint32(v), name, true
}

// Vendor is the organisation an OID belongs to, or "": Of without the number.
func Vendor(oid string) string {
	_, name, _ := Of(oid)
	return name
}

// Updated is the date of the registry the table was made from.
func Updated() string {
	return load().updated
}
