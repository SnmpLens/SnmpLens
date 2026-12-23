package netaddr

import (
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"strconv"
	"strings"
)

// The subnet calculator: what a network written any of the usual ways holds.
// Pure, and in both families — an IPv6 network has no broadcast and no
// reserved first address a host could not hold.

// Subnet is a network, and the address it was asked about.
type Subnet struct {
	// Address is the address typed, which need not be the network's own.
	Address netip.Addr
	Network netip.Prefix
	// First and Last are the addresses a host can have. Broadcast is not
	// valid where there is none: IPv6, and an IPv4 /31 or /32 (RFC 3021).
	First, Last, Broadcast netip.Addr
	// Mask and Wildcard are IPv4's, "" for IPv6.
	Mask, Wildcard string
	// Addresses is every address of the network, Hosts those a host can have.
	Addresses, Hosts *big.Int
	// Scope is what the registries reserve the whole network for (Scopes),
	// "" when it holds addresses of more than one kind.
	Scope string
}

// The scopes: what RFC 6890's registries and the ones after it reserve a
// range for, ScopePublic being what no entry covers.
const (
	ScopePublic        = "public"
	ScopePrivate       = "private"
	ScopeShared        = "shared"
	ScopeLoopback      = "loopback"
	ScopeLinkLocal     = "linkLocal"
	ScopeMulticast     = "multicast"
	ScopeDocumentation = "documentation"
	ScopeBenchmark     = "benchmark"
	ScopeThisNetwork   = "thisNetwork"
	ScopeReserved      = "reserved"
)

// Scopes is every scope a Subnet may name.
func Scopes() []string {
	return []string{ScopePublic, ScopePrivate, ScopeShared, ScopeLoopback, ScopeLinkLocal, ScopeMulticast,
		ScopeDocumentation, ScopeBenchmark, ScopeThisNetwork, ScopeReserved}
}

var reservedRanges = []struct {
	prefix netip.Prefix
	scope  string
}{
	{netip.MustParsePrefix("0.0.0.0/8"), ScopeThisNetwork},
	{netip.MustParsePrefix("10.0.0.0/8"), ScopePrivate},
	{netip.MustParsePrefix("100.64.0.0/10"), ScopeShared},
	{netip.MustParsePrefix("127.0.0.0/8"), ScopeLoopback},
	{netip.MustParsePrefix("169.254.0.0/16"), ScopeLinkLocal},
	{netip.MustParsePrefix("172.16.0.0/12"), ScopePrivate},
	{netip.MustParsePrefix("192.0.2.0/24"), ScopeDocumentation},
	{netip.MustParsePrefix("192.168.0.0/16"), ScopePrivate},
	{netip.MustParsePrefix("198.18.0.0/15"), ScopeBenchmark},
	{netip.MustParsePrefix("198.51.100.0/24"), ScopeDocumentation},
	{netip.MustParsePrefix("203.0.113.0/24"), ScopeDocumentation},
	{netip.MustParsePrefix("224.0.0.0/4"), ScopeMulticast},
	{netip.MustParsePrefix("240.0.0.0/4"), ScopeReserved},
	{netip.MustParsePrefix("::1/128"), ScopeLoopback},
	{netip.MustParsePrefix("2001:db8::/32"), ScopeDocumentation},
	{netip.MustParsePrefix("3fff::/20"), ScopeDocumentation},
	{netip.MustParsePrefix("fc00::/7"), ScopePrivate},
	{netip.MustParsePrefix("fe80::/10"), ScopeLinkLocal},
	{netip.MustParsePrefix("ff00::/8"), ScopeMulticast},
}

// What a network may be refused for.
var (
	ErrNoSubnetSize = errors.New("the size of the network is missing: write it as /24, or as a mask such as 255.255.255.0")
	ErrNotASubnet   = errors.New("not a network")
)

// ParseSubnet reads a network: "10.1.2.3/20", "10.1.2.3 255.255.240.0",
// "10.1.2.3/255.255.240.0", the wildcard an access list writes
// ("10.1.2.3 0.0.15.255"), or an IPv6 one with its length.
func ParseSubnet(s string) (Subnet, error) {
	s = strings.TrimSpace(s)
	address, size, found := strings.Cut(s, "/")
	if !found {
		if f := strings.Fields(s); len(f) == 2 {
			address, size, found = f[0], f[1], true
		}
	}
	a, err := netip.ParseAddr(NormaliseTarget(address))
	if err != nil || a.Zone() != "" {
		return Subnet{}, fmt.Errorf("%q is %w", s, ErrNotASubnet)
	}
	a = a.Unmap()
	size = strings.TrimSpace(size)
	if !found || size == "" {
		return Subnet{}, ErrNoSubnetSize
	}
	bits, err := prefixLength(size, a)
	if err != nil {
		return Subnet{}, err
	}
	return subnetOf(a, bits), nil
}

// prefixLength reads a size as a length, a mask or a wildcard. 0.0.0.0 is the
// mask of everything and 255.255.255.255 that of one address, as a mask reads
// them: a wildcard is only what is no mask.
func prefixLength(size string, a netip.Addr) (int, error) {
	if n, err := strconv.Atoi(size); err == nil {
		if n < 0 || n > a.BitLen() {
			return 0, fmt.Errorf("/%d is %w: an address has %d bits", n, ErrNotASubnet, a.BitLen())
		}
		return n, nil
	}
	m, err := netip.ParseAddr(size)
	if err != nil || !m.Is4() || !a.Is4() {
		return 0, fmt.Errorf("%q is %w's size", size, ErrNotASubnet)
	}
	v := uint32Of(m)
	for _, mask := range []uint32{v, ^v} {
		n := 0
		for n < 32 && mask&(1<<(31-n)) != 0 {
			n++
		}
		if mask == maskOf(n) {
			return n, nil
		}
	}
	return 0, fmt.Errorf("%s is %w's mask: its ones must come first", size, ErrNotASubnet)
}

func uint32Of(a netip.Addr) uint32 {
	b := a.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

func maskOf(bits int) uint32 { return uint32(uint64(0xffffffff) << (32 - bits)) }

func dotted(v uint32) string {
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}).String()
}

func subnetOf(a netip.Addr, bits int) Subnet {
	p := netip.PrefixFrom(a, bits).Masked()
	last := LastOf(p)
	s := Subnet{Address: a, Network: p, First: p.Addr(), Last: last, Scope: scopeOf(p)}
	s.Addresses = new(big.Int).Lsh(big.NewInt(1), uint(a.BitLen()-bits))
	s.Hosts = new(big.Int).Set(s.Addresses)
	if a.Is4() {
		m := maskOf(bits)
		s.Mask, s.Wildcard = dotted(m), dotted(^m)
		if bits < 31 {
			s.First, s.Last, s.Broadcast = p.Addr().Next(), last.Prev(), last
			s.Hosts.Sub(s.Hosts, big.NewInt(2))
		}
	}
	return s
}

// LastOf is the last address of p.
func LastOf(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().AsSlice()
	for i := range b {
		if free := (i+1)*8 - p.Bits(); free > 0 {
			b[i] |= byte(1<<min(free, 8) - 1)
		}
	}
	a, _ := netip.AddrFromSlice(b)
	return a
}

func scopeOf(p netip.Prefix) string {
	for _, r := range reservedRanges {
		if !r.prefix.Overlaps(p) {
			continue
		}
		if r.prefix.Bits() <= p.Bits() {
			return r.scope
		}
		return ""
	}
	return ScopePublic
}

// Split divides the network into networks of bits, at most limit of them, and
// says how many there are: a /8 holds 65 536 /24, and a /64 more /128 than
// anything can list.
func (s Subnet) Split(bits, limit int) ([]netip.Prefix, *big.Int, error) {
	if bits < s.Network.Bits() || bits > s.Address.BitLen() {
		return nil, nil, fmt.Errorf("a /%d is not divided into /%d", s.Network.Bits(), bits)
	}
	total := new(big.Int).Lsh(big.NewInt(1), uint(bits-s.Network.Bits()))
	var parts []netip.Prefix
	for a := s.Network.Addr(); len(parts) < limit && a.IsValid() && s.Network.Contains(a); {
		p := netip.PrefixFrom(a, bits)
		parts = append(parts, p)
		a = LastOf(p).Next()
	}
	return parts, total, nil
}
