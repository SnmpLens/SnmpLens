//go:build !js

package dnscheck

import (
	"context"
	"crypto/x509"
	"net/netip"
	"time"
)

// Root is where names begin: the addresses of the servers of the root, and the digests of its
// keys, as DS records. A network that has a root of its own has others than the Internet's.
type Root struct {
	Servers []netip.Addr
	Keys    []string

	// What a test has of its own: where an address is, the system's servers, the time, and
	// who may sign a certificate.
	at     func(netip.Addr) netip.AddrPort
	system func(context.Context) []string
	now    func() time.Time
	signed *x509.CertPool
}

// Internet is the root everybody has: the addresses are those of
// https://www.internic.net/domain/named.root, from A to M, and the digests those of
// https://data.iana.org/root-anchors/root-anchors.xml, the key of 2017 and the one of 2024
// that takes its place.
var Internet = Root{
	Servers: addresses("198.41.0.4", "170.247.170.2", "192.33.4.12", "199.7.91.13", "192.203.230.10", "192.5.5.241",
		"192.112.36.4", "198.97.190.53", "192.36.148.17", "192.58.128.30", "193.0.14.129", "199.7.83.42", "202.12.27.33",
		"2001:503:ba3e::2:30", "2801:1b8:10::b", "2001:500:2::c", "2001:500:2d::d", "2001:500:a8::e", "2001:500:2f::f",
		"2001:500:12::d0d", "2001:500:1::53", "2001:7fe::53", "2001:503:c27::2:30", "2001:7fd::1", "2001:500:9f::42", "2001:dc3::35"),
	Keys: []string{
		". IN DS 20326 8 2 E06D44B80B8F1D39A95C0B0D7C65D08458E880409BBC683457104237C7F8EC8D",
		". IN DS 38696 8 2 683D2D0ACB8C9B712A1948B27F741219298D0A450D612C483AF444A4C0FB2B16",
	},
}

func addresses(all ...string) []netip.Addr {
	out := make([]netip.Addr, len(all))
	for i, a := range all {
		out[i] = netip.MustParseAddr(a)
	}
	return out
}
