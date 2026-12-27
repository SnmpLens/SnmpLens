// Package ipscan finds the hosts of a range of addresses whether or not they
// speak SNMP, as an IP scanner does: each address is sent an echo request and
// a TCP connection to each port asked, and a host is there when any of them
// is answered — a refused connection is an answer too, since only a host sends
// the reset. What answered is named by reverse DNS and given the link-layer
// address the system learnt for it.
//
// It is the Network tab's IP scanner, beside the discovery, which finds what
// answers SNMP and nothing else. Pure but for the probes, which a test gives.
package ipscan

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// MaxHosts caps a scan, as snmp.MaxDiscoveryHosts caps a discovery and for the
// same reason: the range is counted before anything is listed, or 10.0.0.0/8
// would be sixteen million addresses in memory before the first packet.
const MaxHosts = 65536

// MaxPorts caps the ports asked of each host.
const MaxPorts = 256

// maxRangeText is as long as MaxHosts addresses may be written.
const maxRangeText = 48 * MaxHosts

// Refusal is what is wrong with a range or a list of ports as it was typed: its code, by
// which a window says it in its own language, and the part of what was typed it is about.
type Refusal struct{ Code, Part, Text string }

func (r *Refusal) Error() string { return r.Text }

// What a refusal is about.
const (
	NotARange     = "notARange"
	RangeTooLarge = "rangeTooLarge"
	NotPorts      = "notPorts"
	TooManyPorts  = "tooManyPorts"
)

func refused(code, part, format string, args ...any) error {
	return &Refusal{code, part, fmt.Sprintf(format, args...)}
}

// ParseRange reads the addresses a person types: an address, a prefix
// (192.168.1.0/24, 2001:db8::/120), a span (192.168.1.10-192.168.1.50, or
// 192.168.1.10-50 for the last part of an IPv4 address), or several of them
// separated by commas or spaces. The addresses come once each, in the order
// written. An IPv4 prefix leaves out its network and broadcast addresses, as
// the discovery does, which no host holds.
func ParseRange(s string) ([]netip.Addr, error) {
	if len(s) > maxRangeText {
		return nil, refused(RangeTooLarge, "", "that is too long for a range of addresses")
	}
	var out []netip.Addr
	listed := 0
	seen := map[netip.Addr]bool{}
	add := func(a netip.Addr) error {
		if seen[a] {
			return nil
		}
		if len(out) == MaxHosts {
			return refused(RangeTooLarge, "", "more than %d addresses: scan a smaller range", MaxHosts)
		}
		seen[a] = true
		out = append(out, a)
		return nil
	}
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' })
	if len(fields) == 0 {
		return nil, refused(NotARange, "", "no address to scan")
	}
	for _, f := range fields {
		addrs, err := parseOne(f)
		if err != nil {
			return nil, err
		}
		// The same prefix a thousand times is no larger a range, and as long to go through.
		if listed += len(addrs); listed > 2*MaxHosts {
			return nil, refused(RangeTooLarge, "", "more than %d addresses: scan a smaller range", MaxHosts)
		}
		for _, a := range addrs {
			if err := add(a); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// parseOne reads one address, prefix or span.
func parseOne(f string) ([]netip.Addr, error) {
	switch {
	case strings.Contains(f, "/"):
		p, err := netip.ParsePrefix(strings.Trim(f, "[]"))
		if err != nil {
			return nil, refused(NotARange, f, "%s is not a prefix", f)
		}
		p = p.Masked()
		hostBits := p.Addr().BitLen() - p.Bits()
		// Counted from the prefix, never by walking: walking is what must
		// not start.
		if hostBits > 16 {
			return nil, refused(RangeTooLarge, f, "%s covers more than %d addresses: scan a prefix of /%d or longer", f, MaxHosts, p.Addr().BitLen()-16)
		}
		n := 1 << hostBits
		addrs := make([]netip.Addr, 0, n)
		for a, i := p.Addr(), 0; i < n; a, i = a.Next(), i+1 {
			addrs = append(addrs, a)
		}
		if p.Addr().Is4() && len(addrs) > 2 {
			addrs = addrs[1 : len(addrs)-1]
		}
		return addrs, nil
	case strings.Contains(f, "-"):
		left, right, _ := strings.Cut(f, "-")
		from, err := addr(left)
		if err != nil {
			return nil, err
		}
		to, err := spanEnd(from, right)
		if err != nil {
			return nil, err
		}
		if to.Less(from) {
			return nil, refused(NotARange, f, "%s ends before it starts", f)
		}
		var addrs []netip.Addr
		for a := from; ; a = a.Next() {
			if len(addrs) == MaxHosts {
				return nil, refused(RangeTooLarge, f, "%s covers more than %d addresses: scan a smaller range", f, MaxHosts)
			}
			addrs = append(addrs, a)
			if a == to {
				return addrs, nil
			}
		}
	}
	a, err := addr(f)
	if err != nil {
		return nil, err
	}
	return []netip.Addr{a}, nil
}

// addr reads an address, with the brackets people paste around IPv6.
func addr(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(s), "[]"))
	if err != nil {
		return netip.Addr{}, refused(NotARange, strings.TrimSpace(s), "%s is not an IP address", strings.TrimSpace(s))
	}
	return a.Unmap(), nil
}

// spanEnd is where a span ends: an address of the same family, or for IPv4 the
// last part alone, 192.168.1.10-50.
func spanEnd(from netip.Addr, s string) (netip.Addr, error) {
	s = strings.TrimSpace(s)
	if n, err := strconv.Atoi(s); err == nil && from.Is4() {
		if n < 0 || n > 255 {
			return netip.Addr{}, refused(NotARange, s, "%d is not the last part of an IPv4 address", n)
		}
		b := from.As4()
		b[3] = byte(n)
		return netip.AddrFrom4(b), nil
	}
	to, err := addr(s)
	if err != nil {
		return netip.Addr{}, err
	}
	if to.Is4() != from.Is4() {
		return netip.Addr{}, refused(NotARange, s, "%s and %s are not of one family", from, to)
	}
	return to, nil
}

// ParsePorts reads the TCP ports to ask: numbers and spans separated by
// commas or spaces, 22,80,443,8000-8010. Each comes once, in ascending order;
// none at all is a scan by echo alone.
func ParsePorts(s string) ([]int, error) {
	if len(s) > 16*MaxPorts {
		return nil, refused(TooManyPorts, "", "more than %d ports: ask fewer", MaxPorts)
	}
	var out []int
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' }) {
		left, right, span := strings.Cut(f, "-")
		from, err := port(left)
		if err != nil {
			return nil, err
		}
		to := from
		if span {
			if to, err = port(right); err != nil {
				return nil, err
			}
			if to < from {
				return nil, refused(NotPorts, f, "%s ends before it starts", f)
			}
		}
		for p := from; p <= to; p++ {
			if !slices.Contains(out, p) {
				if len(out) == MaxPorts {
					return nil, refused(TooManyPorts, "", "more than %d ports: ask fewer", MaxPorts)
				}
				out = append(out, p)
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

func port(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 65535 {
		return 0, refused(NotPorts, strings.TrimSpace(s), "%s is not a TCP port", strings.TrimSpace(s))
	}
	return n, nil
}
