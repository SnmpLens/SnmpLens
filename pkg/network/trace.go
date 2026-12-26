package network

import (
	"context"

	"SnmpLens/pkg/netaddr"
)

// TracerouteHop is a router on the way to a host, or the host at the end of it, and how
// long three probes took to come back from it: "*" for one that did not.
type TracerouteHop struct {
	Hop     int    `json:"hop"`
	IP      string `json:"ip"`
	RTT1    string `json:"rtt1"`
	RTT2    string `json:"rtt2"`
	RTT3    string `json:"rtt3"`
	Timeout bool   `json:"timeout"`
}

// Traceroute finds the routers on the way to a host. onHop, when not nil, is given each as
// it is known, in order, so a window can show the route growing; they are also returned
// together at the end. Ending the context ends it, which is no failure.
func Traceroute(ctx context.Context, target string, onHop func(TracerouteHop)) ([]TracerouteHop, error) {
	// A target that names its SNMP port ("10.0.0.5:1161") is still that host.
	target, _ = netaddr.SplitTarget(target, 0)
	// Checked before it becomes an argument of the system's program, where that is what
	// finds the way. There is no shell, so nothing can be injected as a command, but a
	// value starting with a dash IS read as an option by tracert and by traceroute.
	if err := netaddr.ValidTarget(target); err != nil {
		return nil, err
	}
	var hops []TracerouteHop
	err := trace(ctx, target, func(h TracerouteHop) {
		hops = append(hops, h)
		if onHop != nil {
			onHop(h)
		}
	})
	if ctx.Err() != nil {
		return hops, nil
	}
	return hops, err
}
