package app

import (
	"context"
	"net/netip"
	"time"

	"SnmpLens/pkg/ipscan"
)

// What is asked about the machines plugged into the switches of a map, which say
// nothing by SNMP: their names, of the DNS, and, when a person asks for it,
// whether they are there. From the server, in a team's window (teamtools.go).

// machinePorts are the TCP ports a machine is tried on, by which it is told what it
// is: a shell, a web page, files shared, a desktop, a printer, a camera, a telephone.
var machinePorts = []int{22, 80, 443, 445, 554, 3389, 5060, 9100}

// machineTimeout is how long an echo or a connection waits: they are on this
// network, or one near it.
const machineTimeout = time.Second

// NameMachines asks the DNS for the name of each address, "" for one it has none
// for.
func (l *Lifecycle) NameMachines(ctx context.Context, addresses []netip.Addr) map[netip.Addr]string {
	ips := make([]string, len(addresses))
	for i, a := range addresses {
		ips[i] = a.String()
	}
	found := l.a.namesOf(ctx, ips, func(int) {})
	out := make(map[netip.Addr]string, len(addresses))
	for i, a := range addresses {
		if names, asked := found[ips[i]]; asked {
			out[a] = ""
			if len(names) > 0 {
				out[a] = trimDot(names[0])
			}
		}
	}
	return out
}

// TryMachines sends each address an echo and tries a few ports. found is told
// each that answers, from the goroutines that ask.
func (l *Lifecycle) TryMachines(ctx context.Context, addresses []netip.Addr, found func(ipscan.Host)) error {
	return l.a.place().try(ctx, addresses, found)
}

func (here) try(ctx context.Context, addresses []netip.Addr, found func(ipscan.Host)) error {
	probes, err := ipscan.System()
	if err != nil {
		return err
	}
	ipscan.Scan(ctx, ipscan.Request{Addresses: addresses, Ports: machinePorts, Timeout: machineTimeout}, probes, found, func(int, int) {})
	return nil
}
