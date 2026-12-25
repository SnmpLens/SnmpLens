package routes

import (
	"net/netip"
	"slices"

	"SnmpLens/pkg/netaddr"
)

// Owners says which devices answer to an address: what turns a next hop into a
// device's name.
type Owners map[netip.Addr][]string

// Know records a device by the address it is asked at, which may name a port or
// be a host's name, and by those it gives.
func (o Owners) Know(device string, addresses ...netip.Addr) {
	host, _ := netaddr.SplitTarget(device, 0)
	if a, err := netip.ParseAddr(host); err == nil && !a.IsLoopback() {
		o.add(a.Unmap().WithZone(""), device)
	}
	for _, a := range addresses {
		o.add(a, device)
	}
}

func (o Owners) add(a netip.Addr, device string) {
	if !slices.Contains(o[a], device) {
		o[a] = append(o[a], device)
	}
}

// Of is the devices an address is of: none that is known, one, or several when
// it is given twice, as a virtual router's is, or used at two sites.
func (o Owners) Of(a netip.Addr) []string {
	if !a.IsValid() {
		return nil
	}
	return o[a.Unmap().WithZone("")]
}
