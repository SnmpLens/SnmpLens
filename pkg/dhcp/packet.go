// Package dhcp looks for the DHCP servers of the networks this computer is on: it broadcasts a
// DISCOVER and listens to every OFFER. It never sends a REQUEST, so no address is taken.
package dhcp

import (
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The kinds of message there are (RFC 2131), of which one is sent and one is heard.
const (
	discover = 1
	offer    = 2
)

const (
	headLength = 236
	magic      = 0x63825363
	ethernet   = 1
	broadcasts = 0x8000
)

// The options read (RFC 2132 and those that came after).
const (
	optMask        = 1
	optRouter      = 3
	optDNS         = 6
	optDomain      = 15
	optMTU         = 26
	optNTP         = 42
	optVendorData  = 43
	optLease       = 51
	optOverload    = 52
	optKind        = 53
	optServer      = 54
	optAsked       = 55
	optMost        = 57
	optRenew       = 58
	optRebind      = 59
	optClass       = 60
	optTFTP        = 66
	optBootFile    = 67
	optArch        = 93
	optUNDI        = 94
	optSearch      = 119
	optRoutes      = 121
	optTFTPServers = 150
	optRoutesMS    = 249
	optWPAD        = 252
)

// asked are the options a computer that starts asks for.
var asked = []byte{optMask, optRouter, optDNS, optDomain, optMTU, optNTP, optVendorData, optLease, optServer, optRenew, optRebind, optTFTP, optBootFile,
	optSearch, optRoutes, optTFTPServers, optRoutesMS, optWPAD}

// ask is a DISCOVER for the card of that address: secs is how long it says it has waited,
// which a server that stands by for another looks at, and boot whether it is a machine that
// starts by the network.
func ask(xid uint32, mac net.HardwareAddr, secs uint16, boot bool) []byte {
	b := make([]byte, headLength, 400)
	b[0], b[1], b[2] = 1, ethernet, 6
	binary.BigEndian.PutUint32(b[4:], xid)
	binary.BigEndian.PutUint16(b[8:], secs)
	binary.BigEndian.PutUint16(b[10:], broadcasts) // it has no address to be answered at
	copy(b[28:34], mac)
	b = binary.BigEndian.AppendUint32(b, magic)
	option := func(code byte, value ...byte) { b = append(append(b, code, byte(len(value))), value...) }
	option(optKind, discover)
	option(optMost, 1500>>8, 1500&0xff)
	option(optAsked, asked...)
	if boot {
		option(optClass, []byte("PXEClient:Arch:00007:UNDI:003016")...)
		option(optArch, 0, 7) // UEFI, 64 bits
		option(optUNDI, 1, 3, 16)
	}
	b = append(b, 255)
	for len(b) < 300 { // the shortest some relays pass on
		b = append(b, 0)
	}
	return b
}

// Offer is what a server says it would give, on one card of this computer.
type Offer struct {
	Card string `json:"card"`
	// Server is what it calls itself, From where the answer came from, and MAC the card of
	// that address: a relay's when Relay, the address it was passed on by, is there.
	Server netip.Addr `json:"server"`
	From   netip.Addr `json:"from"`
	MAC    string     `json:"mac,omitempty"`
	Relay  netip.Addr `json:"relay,omitzero"`
	// After is how long the answer took.
	After time.Duration `json:"after"`

	Address netip.Addr    `json:"address,omitzero"`
	Bits    int           `json:"bits,omitempty"`
	Routers []netip.Addr  `json:"routers,omitempty"`
	DNS     []netip.Addr  `json:"dns,omitempty"`
	Domain  string        `json:"domain,omitempty"`
	Search  []string      `json:"search,omitempty"`
	NTP     []netip.Addr  `json:"ntp,omitempty"`
	Lease   time.Duration `json:"lease,omitempty"`
	Renew   time.Duration `json:"renew,omitempty"`
	Rebind  time.Duration `json:"rebind,omitempty"`
	MTU     int           `json:"mtu,omitempty"`
	Routes  []Route       `json:"routes,omitempty"`
	// Proxy is where a browser is told to find how to go out.
	Proxy string `json:"proxy,omitempty"`

	// What a machine that starts by the network is told: from which server, and which file.
	// BootOnly says that it answers such a machine alone: it stands beside the server that
	// gives the addresses.
	BootServer string `json:"bootServer,omitempty"`
	BootFile   string `json:"bootFile,omitempty"`
	BootOnly   bool   `json:"bootOnly,omitempty"`
}

// Route is one given with the address.
type Route struct {
	To  netip.Prefix `json:"to"`
	Via netip.Addr   `json:"via"`
}

// Network is the one the address offered is in, none without a mask.
func (o *Offer) Network() netip.Prefix {
	if !o.Address.IsValid() || o.Bits == 0 {
		return netip.Prefix{}
	}
	return netip.PrefixFrom(o.Address, o.Bits).Masked()
}

var errNotOne = errors.New("no DHCP offer")

// read reads an OFFER, and gives which question it answers. Another message is an error.
func read(b []byte) (xid uint32, o Offer, err error) {
	if len(b) < headLength+4 || b[0] != 2 || b[1] != ethernet || binary.BigEndian.Uint32(b[headLength:]) != magic {
		return 0, o, errNotOne
	}
	xid = binary.BigEndian.Uint32(b[4:])
	options := map[byte][]byte{}
	gather(options, b[headLength+4:])
	sname, file := b[44:108], b[108:236]
	// The two fields may hold options instead of what they are for.
	var over byte
	if v := options[optOverload]; len(v) == 1 {
		over = v[0]
	}
	if over&1 != 0 {
		gather(options, file)
		file = nil
	}
	if over&2 != 0 {
		gather(options, sname)
		sname = nil
	}
	if kind := options[optKind]; len(kind) != 1 || kind[0] != offer {
		return 0, o, errNotOne
	}
	addr := func(at int) netip.Addr {
		a := netip.AddrFrom4([4]byte(b[at : at+4]))
		if a.IsUnspecified() {
			return netip.Addr{}
		}
		return a
	}
	o.Address, o.Relay = addr(16), addr(24)
	if s := addresses(options[optServer]); len(s) > 0 {
		o.Server = s[0]
	}
	if m := options[optMask]; len(m) == 4 {
		if ones, size := net.IPMask(m).Size(); size == 32 {
			o.Bits = ones
		}
	}
	o.Routers, o.DNS, o.NTP = addresses(options[optRouter]), addresses(options[optDNS]), addresses(options[optNTP])
	o.Domain, o.Proxy = text(options[optDomain]), text(options[optWPAD])
	o.Search = names(options[optSearch])
	o.Lease, o.Renew, o.Rebind = seconds(options[optLease]), seconds(options[optRenew]), seconds(options[optRebind])
	if m := options[optMTU]; len(m) == 2 {
		o.MTU = int(binary.BigEndian.Uint16(m))
	}
	o.Routes = routes(options[optRoutes])
	if len(o.Routes) == 0 {
		o.Routes = routes(options[optRoutesMS])
	}
	o.BootFile = text(options[optBootFile])
	if o.BootFile == "" {
		o.BootFile = text(file)
	}
	o.BootServer = text(options[optTFTP])
	if o.BootServer == "" {
		o.BootServer = text(sname)
	}
	if t := addresses(options[optTFTPServers]); o.BootServer == "" && len(t) > 0 {
		o.BootServer = t[0].String()
	}
	if next := addr(20); o.BootServer == "" && next.IsValid() && o.BootFile != "" {
		o.BootServer = next.String()
	}
	return xid, o, nil
}

// gather reads options: one that is there twice is one that was cut in two (RFC 3396).
func gather(into map[byte][]byte, b []byte) {
	for len(b) > 0 {
		code := b[0]
		if code == 255 {
			return
		}
		if code == 0 {
			b = b[1:]
			continue
		}
		if len(b) < 2 || len(b) < 2+int(b[1]) {
			return
		}
		into[code] = append(into[code], b[2:2+int(b[1])]...)
		b = b[2+int(b[1]):]
	}
}

func addresses(b []byte) []netip.Addr {
	var out []netip.Addr
	for ; len(b) >= 4; b = b[4:] {
		if a := netip.AddrFrom4([4]byte(b[:4])); !a.IsUnspecified() {
			out = append(out, a)
		}
	}
	return out
}

// forever is a lease that never ends.
const forever = 0xffffffff

// Forever is how such a lease is given here.
const Forever = time.Duration(1<<63 - 1)

func seconds(b []byte) time.Duration {
	if len(b) != 4 {
		return 0
	}
	n := binary.BigEndian.Uint32(b)
	if n == forever {
		return Forever
	}
	return time.Duration(n) * time.Second
}

// text is a string as a server wrote it, up to its end, without what would not be shown as
// it is.
func text(b []byte) string {
	for i, c := range b {
		if c == 0 {
			b = b[:i]
			break
		}
	}
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, string(b)))
}

// names reads a list of domains, written as the DNS writes them (RFC 3397): the end of a name
// may point into one before it.
func names(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	var out []string
	for at := 0; at < len(b) && len(out) < 32; {
		name, next, ok := domain(b, at)
		if !ok {
			break
		}
		if name != "" {
			out = append(out, name)
		}
		at = next
	}
	return out
}

func domain(b []byte, at int) (name string, next int, ok bool) {
	var labels []string
	for jumps, length := 0, 0; ; {
		if at >= len(b) {
			return "", 0, false
		}
		n := int(b[at])
		switch {
		case n == 0:
			if next == 0 {
				next = at + 1
			}
			return strings.Join(labels, "."), next, true
		case n&0xc0 == 0xc0:
			if at+1 >= len(b) || jumps == 8 {
				return "", 0, false
			}
			if next == 0 {
				next = at + 2
			}
			at = (n&0x3f)<<8 | int(b[at+1])
			jumps++
		case n&0xc0 != 0 || at+1+n > len(b) || length+n > 255:
			return "", 0, false
		default:
			labels = append(labels, text(b[at+1:at+1+n]))
			at += 1 + n
			length += n + 1
		}
	}
}

// routes reads those of RFC 3442: how long the prefix is, as many octets as it takes, then the
// router.
func routes(b []byte) []Route {
	var out []Route
	for len(b) > 0 {
		bits := int(b[0])
		size := (bits + 7) / 8
		if bits > 32 || len(b) < 1+size+4 {
			return out
		}
		var to [4]byte
		copy(to[:], b[1:1+size])
		out = append(out, Route{netip.PrefixFrom(netip.AddrFrom4(to), bits).Masked(), netip.AddrFrom4([4]byte(b[1+size : 5+size]))})
		b = b[5+size:]
	}
	return out
}
