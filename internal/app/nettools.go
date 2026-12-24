package app

import (
	"context"

	"SnmpLens/pkg/network"
)

// The Network tab's small tools, the native window's alone.

// LookupDNS asks a DNS server, the system's unless q names one.
func (l *Lifecycle) LookupDNS(ctx context.Context, q network.DNSQuery) (network.DNSAnswer, error) {
	return network.LookupDNS(ctx, q)
}

// Wake sends the packet that wakes a machine, and says where it was sent.
func (l *Lifecycle) Wake(mac, to string) ([]string, error) { return network.Wake(mac, to) }
