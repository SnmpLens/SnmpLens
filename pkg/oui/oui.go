// Package oui says who made a network card, from its hardware address.
//
// The IEEE sells blocks of addresses to those who make cards, by their first six
// digits, or seven or nine where it divided a block among several. oui.tsv is its
// registries reduced to the prefix and the organisation, written by tools/oui.mjs
// and embedded as text so that an update is a diff somebody can read. It is read
// once, on the first lookup.
package oui

import (
	_ "embed"
	"slices"
	"strconv"
	"strings"
	"sync"
)

//go:embed oui.tsv
var data string

// digits are the lengths of the prefixes, the longest first: a divided block is
// named by its parts.
var digits = []int{9, 7, 6}

type table struct {
	keys  []uint64
	names []string
}

var load = sync.OnceValue(func() table { return parse(data) })

// key orders the prefixes as the file does: by their length, then as numbers.
func key(prefix string) (uint64, bool) {
	n, err := strconv.ParseUint(prefix, 16, 40)
	return uint64(len(prefix))<<40 | n, err == nil
}

// parse reads the table. The names are pieces of the embedded text, and cost no
// copy.
func parse(text string) table {
	lines := strings.Count(text, "\n")
	t := table{keys: make([]uint64, 0, lines), names: make([]string, 0, lines)}
	for line := range strings.Lines(text) {
		prefix, name, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "\t")
		if !ok || prefix[0] == '#' {
			continue
		}
		if k, ok := key(prefix); ok {
			t.keys, t.names = append(t.keys, k), append(t.names, name)
		}
	}
	return t
}

// hexadecimal is an address's digits, "" for what is no hardware address.
func hexadecimal(mac string) string {
	s := strings.Map(func(r rune) rune {
		if r == ':' || r == '-' || r == '.' {
			return -1
		}
		return r
	}, mac)
	if _, err := strconv.ParseUint(s, 16, 48); err != nil || len(s) != 12 {
		return ""
	}
	return s
}

// Maker is who made the card that has an address, "" when nobody is known to: for
// one that was made up (Made), for one of a block the IEEE keeps private, and for
// what is no address.
func Maker(mac string) string {
	s := hexadecimal(mac)
	if s == "" || Made(mac) {
		return ""
	}
	t := load()
	for _, n := range digits {
		k, _ := key(s[:n])
		if i, ok := slices.BinarySearch(t.keys, k); ok {
			return t.names[i]
		}
	}
	return ""
}

// Made says that an address was made up by what has it rather than given by a
// maker: a telephone that hides behind another one on each Wi-Fi network, a
// virtual machine, a container.
func Made(mac string) bool {
	s := hexadecimal(mac)
	if s == "" {
		return false
	}
	first, _ := strconv.ParseUint(s[:2], 16, 8)
	return first&2 != 0
}
