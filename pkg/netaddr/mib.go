package netaddr

import (
	"net/netip"
	"strconv"
	"strings"
)

// Addresses and masks as an agent's tables give them.

// OfIndex reads the index of ipAddressTable (RFC 4293): the kind, the length,
// then the octets, a zone after an address of one interface.
func OfIndex(instance string) netip.Addr {
	arcs := strings.Split(instance, ".")
	if len(arcs) < 2 {
		return netip.Addr{}
	}
	n, err := strconv.Atoi(arcs[1])
	want := map[string]int{"1": 4, "2": 16, "3": 4, "4": 16}[arcs[0]]
	if err != nil || want == 0 || n < want || len(arcs) != 2+n {
		return netip.Addr{}
	}
	b := make([]byte, want)
	for i := range b {
		v, err := strconv.ParseUint(arcs[2+i], 10, 8)
		if err != nil {
			return netip.Addr{}
		}
		b[i] = byte(v)
	}
	addr, _ := netip.AddrFromSlice(b)
	return addr
}

// IndexOf is an address as an index writes it, OfIndex's other way: an
// InetAddressType, the length and the octets.
func IndexOf(a netip.Addr) string {
	octets := a.AsSlice()
	kind := "1"
	if len(octets) > 4 {
		kind = "2"
	}
	parts := []string{kind, strconv.Itoa(len(octets))}
	for _, o := range octets {
		parts = append(parts, strconv.Itoa(int(o)))
	}
	return strings.Join(parts, ".")
}

// MaskBits is the length of a mask's prefix, or -1 for what is none.
func MaskBits(mask string) int {
	m, err := netip.ParseAddr(mask)
	if err != nil || !m.Is4() {
		return -1
	}
	bits, ended := 0, false
	for _, b := range m.As4() {
		for i := 7; i >= 0; i-- {
			switch set := b>>i&1 == 1; {
			case set && ended:
				return -1
			case set:
				bits++
			default:
				ended = true
			}
		}
	}
	return bits
}
