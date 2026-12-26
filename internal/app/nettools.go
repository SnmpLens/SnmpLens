package app

import (
	"context"
	"time"

	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/network"
)

// NetTools are the tools of the Network tab that have something leave over the network of
// one computer: this one or, in a team's window, the server, which reaches what this one may
// not (teamtools.go). They are the native window's; the classic one has its ping and its
// traceroute, from this computer.
//
// Each ends with its context, which is no failure, and says what it finds as it finds it,
// from goroutines of its own.
type NetTools interface {
	// Ping gives what became of each echo.
	Ping(ctx context.Context, o network.PingOptions, each func(network.PingReply)) error
	// Trace gives the routers on the way to a host, in order.
	Trace(ctx context.Context, target string, each func(network.TracerouteHop)) error
	// ScanIPs asks every address of a range whether something is there: an echo, a TCP
	// connection to each port, and nothing of SNMP, which the discovery asks. found is told
	// each host as it answers and progress how far it has got. A range or ports that cannot
	// be read are refused before anything is sent.
	ScanIPs(ctx context.Context, req IPScanRequest, found func(ipscan.Host), progress func(done, total int)) (ipscan.Report, error)
	// LookUp asks a DNS server, the computer's own unless q names one.
	LookUp(ctx context.Context, q network.DNSQuery) (network.DNSAnswer, error)
	// Wake sends the packet that wakes a machine, and says where it was sent.
	Wake(ctx context.Context, mac, to string) ([]string, error)
	// From is the computer they leave from.
	From(ctx context.Context) (ToolsComputer, error)
}

// ToolsComputer is what a form asks of the computer the tools leave from.
type ToolsComputer struct {
	// Network is the one it is on, a /24 at most, to offer as the range to scan: "" when
	// it has none, or it is not this person's to know.
	Network string `json:"network,omitempty"`
	// DontFragment says that it can send an echo that must not be cut in pieces.
	DontFragment bool `json:"dontFragment,omitempty"`
}

// IPScanRequest is the IP scanner's form as it was typed: the addresses, the
// ports, how long each probe waits and whether what answered is named.
type IPScanRequest struct {
	Addresses string        `json:"addresses"`
	Ports     string        `json:"ports,omitempty"`
	Timeout   time.Duration `json:"timeout"`
	Names     bool          `json:"names,omitempty"`
}

// NetTools are those of the place this window works from, or this computer's when own is
// true: what one of the two reaches and the other does not is often the answer.
func (l *Lifecycle) NetTools(own bool) NetTools {
	if t := l.a.team; t != nil && !own {
		return serverTools{t}
	}
	return ownTools{}
}

// ownTools leave from this computer.
type ownTools struct{}

func (ownTools) Ping(ctx context.Context, o network.PingOptions, each func(network.PingReply)) error {
	_, err := network.PingLive(ctx, o, each)
	return err
}

func (ownTools) Trace(ctx context.Context, target string, each func(network.TracerouteHop)) error {
	_, err := network.Traceroute(ctx, target, each)
	return err
}

func (ownTools) ScanIPs(ctx context.Context, req IPScanRequest, found func(ipscan.Host), progress func(done, total int)) (ipscan.Report, error) {
	addrs, err := ipscan.ParseRange(req.Addresses)
	if err != nil {
		return ipscan.Report{}, err
	}
	ports, err := ipscan.ParsePorts(req.Ports)
	if err != nil {
		return ipscan.Report{}, err
	}
	probes, err := ipscan.System()
	if err != nil {
		return ipscan.Report{}, err
	}
	return ipscan.Scan(ctx, ipscan.Request{Addresses: addrs, Ports: ports, Timeout: req.Timeout, Names: req.Names}, probes, found, progress), nil
}

func (ownTools) LookUp(ctx context.Context, q network.DNSQuery) (network.DNSAnswer, error) {
	return network.LookupDNS(ctx, q)
}

func (ownTools) Wake(_ context.Context, mac, to string) ([]string, error) {
	return network.Wake(mac, to)
}

func (ownTools) From(context.Context) (ToolsComputer, error) {
	c := ToolsComputer{DontFragment: network.DontFragmentSupported}
	if p, ok := ipscan.LocalPrefix(); ok {
		c.Network = p.String()
	}
	return c, nil
}
