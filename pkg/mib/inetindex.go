package mib

import (
	"fmt"
	"strings"
)

// An InetAddress in an INDEX (RFC 4001 4.1). What its octets are is said by the InetAddressType
// before it, whose value the instance holds too: 1.4.192.168.1.1 is ipv4(1) and 192.168.1.1.
// Read without it the address was hexadecimal, and typed, the eleven letters it is written
// with: the row of something else.

// inetKind is the value of the InetAddressType an address goes with.
type inetKind int64

const (
	inetUntyped inetKind = -1 // no part before it says
	inetUnknown inetKind = 0
	inetDNS     inetKind = 16
)

// inetKinds are those whose addresses have one length, and how each is written.
var inetKinds = map[inetKind]struct {
	octets int
	said   string
}{
	1: {4, "an IPv4 address"},
	2: {16, "an IPv6 address"},
	3: {8, "an IPv4 address and the number of its zone (169.254.0.1%3)"},
	4: {20, "an IPv6 address and the number of its zone (fe80::1%3)"},
}

const mostDNS = 255

// shown is an address of that kind as a person reads it.
func (k inetKind) shown(b []byte) (string, error) {
	kind, known := inetKinds[k]
	switch {
	case known && len(b) != kind.octets, k == inetDNS && (len(b) == 0 || len(b) > mostDNS):
		return "", fmt.Errorf("%d octet(s) are not %s", len(b), k)
	case known:
		return ipAddress(b), nil
	case k == inetUntyped:
		if s, ok := inetAddress(b); ok {
			return s, nil
		}
	}
	return displayOctets(false, b), nil
}

func (k inetKind) String() string {
	if k == inetDNS {
		return "a domain name"
	}
	return inetKinds[k].said
}

// octets are those of an address typed for that kind, as shown writes it or in hexadecimal.
func (k inetKind) octets(value string) ([]uint32, error) {
	if value == "" {
		if k == inetUnknown {
			return nil, nil // which has no address
		}
		return nil, errNoValue
	}
	var address, hex []uint32
	if b, ok := addressOctets(value); ok {
		for _, c := range b {
			address = append(address, uint32(c))
		}
	}
	if h, ok := parseHexOctets(value); ok {
		hex = h
	}
	kind, known := inetKinds[k]
	switch {
	case known && len(address) == kind.octets:
		return address, nil
	case known && len(hex) == kind.octets:
		return hex, nil
	case known:
		return nil, fmt.Errorf("%q is not %s", value, k)
	case k == inetUntyped && address != nil:
		return address, nil
	case hex == nil && address != nil:
		return nil, fmt.Errorf("%q is an address, and the type given for it is not an address's", value)
	}
	b := octetsOf(value)
	if k == inetDNS && (len(b) > mostDNS || hex == nil && strings.ContainsAny(value, " \t")) {
		return nil, fmt.Errorf("%q is not %s", value, k)
	}
	return b, nil
}
