package network

import (
	"net/netip"

	"SnmpLens/pkg/netaddr"
)

// What a text given to a tool is.
const (
	KindAddress = "address"
	KindName    = "name"
	KindRange   = "range"
	KindMAC     = "mac"
)

// KindOf is which of them a text is, "" for none.
func KindOf(text string) string {
	if _, err := ParseMAC(text); err == nil {
		return KindMAC
	}
	if _, err := netip.ParsePrefix(text); err == nil {
		return KindRange
	}
	host, _ := netaddr.SplitTarget(text, 0)
	switch {
	case netaddr.IsIPLiteral(host):
		return KindAddress
	case netaddr.ValidTarget(host) == nil:
		return KindName
	}
	return ""
}
