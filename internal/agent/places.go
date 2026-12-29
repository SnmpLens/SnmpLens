package agent

import (
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"SnmpLens/pkg/netaddr"
)

// Where the network tests may send something, besides the targets granted: what the person
// listed in Settings > Agent (design/mcp.md, step 11). What a device wrote steers the agent
// that reads it, so what is not listed is refused before anything is sent, and a name is held
// to the list as an address is: asked of a DNS server, it carries out whatever is in it.

// MaxPlaces is how many may be listed.
const MaxPlaces = 200

// Why something cannot be listed. The window words each by its code.
var (
	ErrNotAPlace   = &PlaceError{code: "notAPlace", text: "this is not an address, a range of addresses or a domain"}
	ErrPlaceTooBig = &PlaceError{code: "placeTooBig", text: "this range is too wide: a /8 at most, or a /16 in IPv6 outside the private addresses"}
	ErrPlaceOpen   = &PlaceError{code: "placeOpen", text: "anybody can have a name under this domain: list your own"}
	ErrPlacesFull  = &PlaceError{code: "placesFull", text: "the list is full"}
)

// PlaceError is why something is not listed.
type PlaceError struct {
	code, text string
	// Place is what it is about, of several that were typed.
	Place string
}

func (e *PlaceError) Error() string {
	if e.Place != "" {
		return strconv.Quote(e.Place) + ": " + e.text
	}
	return e.text
}
func (e *PlaceError) ErrorCode() string { return e.code }
func (e *PlaceError) Is(err error) bool {
	other, ok := err.(*PlaceError)
	return ok && other.code == e.code
}

// Place is an address, a range of them, or a domain with what is below it.
type Place struct {
	from, to netip.Addr
	domain   string
}

// The widest a range may be: more is the Internet, and the list would hold nothing back.
const (
	widest4 = 8
	widest6 = 16
)

var private6 = []netip.Prefix{netip.MustParsePrefix("fc00::/7"), netip.MustParsePrefix("fe80::/10")}

// ParsePlace reads one as a person writes it: 192.0.2.7, 192.0.2.0/24,
// 192.0.2.10-192.0.2.40 or 192.0.2.10-40, corp.example or *.corp.example.
func ParsePlace(text string) (Place, error) {
	text = netaddr.NormaliseTarget(text)
	if a, err := netip.ParseAddr(text); err == nil {
		a = plain(a)
		return Place{from: a, to: a}, nil
	}
	if strings.Contains(text, "/") {
		p, err := netip.ParsePrefix(text)
		if err != nil {
			return Place{}, ErrNotAPlace
		}
		if p.Addr().Is4In6() {
			// 96 bits of it say that it is an IPv4 one.
			if p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96); !p.IsValid() {
				return Place{}, ErrPlaceTooBig
			}
		}
		return span(p.Masked().Addr(), last(p))
	}
	if left, right, ok := strings.Cut(text, "-"); ok {
		if from, err := netip.ParseAddr(strings.TrimSpace(left)); err == nil {
			from, right = plain(from), strings.TrimSpace(right)
			if n, err := strconv.ParseUint(right, 10, 8); err == nil && from.Is4() {
				b := from.As4()
				b[3] = byte(n)
				return span(from, netip.AddrFrom4(b))
			}
			to, err := netip.ParseAddr(right)
			if err != nil {
				return Place{}, ErrNotAPlace
			}
			return span(from, plain(to))
		}
	}
	name, ok := domainName(strings.TrimPrefix(text, "*."))
	if !ok {
		return Place{}, ErrNotAPlace
	}
	// A suffix the list does not know, "corp" or "lan", is a network's own.
	if suffix, icann := publicsuffix.PublicSuffix(name); suffix == name && (icann || strings.Contains(name, ".")) {
		return Place{}, ErrPlaceOpen
	}
	return Place{domain: name}, nil
}

// ReadPlaces reads what was typed or pasted: several places apart by commas, spaces or lines,
// the address of a page for its host, and a host with its port for the host.
func ReadPlaces(text string) ([]Place, error) {
	text = dash.ReplaceAllString(text, "$1-$2")
	var out []Place
	for _, part := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) }) {
		host, _ := netaddr.SplitTarget(netaddr.Pasted(part), 0)
		p, err := ParsePlace(host)
		if err != nil {
			var why *PlaceError
			if errors.As(err, &why) {
				said := *why
				said.Place = part
				return nil, &said
			}
			return nil, err
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, ErrNotAPlace
	}
	return out, nil
}

// dash is a range written with room around it.
var dash = regexp.MustCompile(`([0-9A-Fa-f:.])\s*[-–]\s*([0-9A-Fa-f:])`)

func span(from, to netip.Addr) (Place, error) {
	if from.BitLen() != to.BitLen() || to.Less(from) {
		return Place{}, ErrNotAPlace
	}
	most := widest4
	if from.Is6() {
		most = widest6
		if slices.ContainsFunc(private6, func(p netip.Prefix) bool { return p.Contains(from) && p.Contains(to) }) {
			most = 0
		}
	}
	if p, _ := from.Prefix(most); !p.Contains(to) {
		return Place{}, ErrPlaceTooBig
	}
	return Place{from: from, to: to}, nil
}

// last is the last address of a prefix.
func last(p netip.Prefix) netip.Addr {
	b := p.Addr().AsSlice()
	for i := p.Bits(); i < len(b)*8; i++ {
		b[i/8] |= 1 << (7 - i%8)
	}
	a, _ := netip.AddrFromSlice(b)
	return a
}

// plain is an address without what it says of the computer it is written on, its zone, and
// an IPv4 one as itself.
func plain(a netip.Addr) netip.Addr { return a.Unmap().WithZone("") }

// String is a place as it is kept and shown.
func (p Place) String() string {
	switch {
	case p.domain != "":
		return p.domain
	case p.from == p.to:
		return p.from.String()
	}
	for bits := range p.from.BitLen() {
		if q, _ := p.from.Prefix(bits); q.Addr() == p.from && last(q) == p.to {
			return q.String()
		}
	}
	return p.from.String() + "-" + p.to.String()
}

// holds says whether all that is between two addresses is in it.
func (p Place) holds(from, to netip.Addr) bool {
	return p.domain == "" && p.from.BitLen() == from.BitLen() && !from.Less(p.from) && !p.to.Less(to)
}

// Reach is where the network tests may go.
type Reach struct {
	places []Place
	// hosts are the granted targets and the reference servers: each itself, and nothing below.
	hosts map[string]bool
}

// ReachOf is the places listed, and some hosts beside them. A line of the file that cannot be
// read gives access to nothing.
func ReachOf(places, hosts []string) Reach {
	r := Reach{hosts: map[string]bool{}}
	for _, text := range places {
		if p, err := ParsePlace(text); err == nil {
			r.places = append(r.places, p)
		}
	}
	for _, h := range hosts {
		if name, ok := HostName(h); ok {
			r.hosts[name] = true
		}
	}
	return r
}

// HostName is a host written in one way: an address in its shortest form, without its zone, or
// a name in lower case, its accents in punycode, without its last dot. It is that text a test
// is then given, so that what was looked for in the list is what is asked.
func HostName(host string) (string, bool) {
	host = netaddr.NormaliseTarget(host)
	if a, err := netip.ParseAddr(host); err == nil {
		return plain(a).String(), true
	}
	return domainName(host)
}

// Host says whether something may be sent to a host, as HostName writes it.
func (r Reach) Host(name string) bool {
	if a, err := netip.ParseAddr(name); err == nil {
		return r.addresses(a, a) || r.hosts[name]
	}
	return r.hosts[name] || slices.ContainsFunc(r.places, func(p Place) bool {
		return p.domain != "" && (name == p.domain || strings.HasSuffix(name, "."+p.domain))
	})
}

// Range says whether something may be sent to every address of a network.
func (r Reach) Range(p netip.Prefix) bool {
	p = p.Masked()
	return p.IsValid() && r.addresses(plain(p.Addr()), plain(last(p)))
}

func (r Reach) addresses(from, to netip.Addr) bool {
	return slices.ContainsFunc(r.places, func(p Place) bool { return p.holds(from, to) })
}

// Name says whether a DNS server may be asked a name. That of an address, or of a range cut
// where the names are, is the address it stands for.
func (r Reach) Name(name string) bool {
	if p, ok := reversed(name); ok {
		return r.Host(p.Addr().String()) && p.IsSingleIP() || r.addresses(p.Addr(), last(p))
	}
	return r.Host(name)
}

// reversed is what a name under in-addr.arpa or ip6.arpa stands for.
func reversed(name string) (netip.Prefix, bool) {
	size, base, bits := 4, 10, 8
	labels, ok := strings.CutSuffix(name, ".in-addr.arpa")
	if !ok {
		size, base, bits = 16, 16, 4
		if labels, ok = strings.CutSuffix(name, ".ip6.arpa"); !ok {
			return netip.Prefix{}, false
		}
	}
	parts := strings.Split(labels, ".")
	if len(parts) > size*8/bits {
		return netip.Prefix{}, false
	}
	b := make([]byte, size)
	for i, part := range parts {
		n, err := strconv.ParseUint(part, base, bits)
		if err != nil || strconv.FormatUint(n, base) != part {
			return netip.Prefix{}, false
		}
		at := (len(parts) - 1 - i) * bits
		b[at/8] |= byte(n) << (8 - bits - at%8)
	}
	a, _ := netip.AddrFromSlice(b)
	return netip.PrefixFrom(a, len(parts)*bits), true
}

// names is how pkg/dnscheck writes one: the underscore of a service's name kept.
var names = idna.New(idna.MapForLookup(), idna.StrictDomainName(false), idna.Transitional(false))

// domainName is a name written in one way, and whether it is one. The last label of an address
// is a number and that of a name is not: some systems read 127.1 as an address.
func domainName(text string) (string, bool) {
	name, err := names.ToASCII(strings.TrimSpace(text))
	if err != nil {
		return "", false
	}
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if name == "" || netaddr.ValidTarget(name) != nil || netaddr.IsIPLiteral(name) {
		return "", false
	}
	end := name[strings.LastIndexByte(name, '.')+1:]
	if _, err := strconv.ParseUint(end, 0, 64); err == nil || strings.Trim(end, "0123456789") == "" {
		return "", false
	}
	return name, true
}
