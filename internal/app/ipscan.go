package app

import (
	"context"
	"time"

	"SnmpLens/pkg/ipscan"
)

// IPScanRequest is the IP scanner's form as it was typed: the addresses, the
// ports, how long each probe waits and whether what answered is named.
type IPScanRequest struct {
	Addresses string
	Ports     string
	Timeout   time.Duration
	Names     bool
}

// ScanIPs is the Network tab's IP scanner: every address of the range asked
// whether something is there — an echo, a TCP connection to each port — with
// nothing of SNMP, which the discovery asks. found is told each host as it
// answers, progress how far the scan has got, both from the scan's
// goroutines; ctx stops it. A range or ports that cannot be read are refused
// before anything is sent.
//
// It is the native window's alone: the webview is removed before anything
// else is added to it (design/native-ui.md, step 7).
func (l *Lifecycle) ScanIPs(ctx context.Context, req IPScanRequest, found func(ipscan.Host), progress func(done, total int)) (ipscan.Report, error) {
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

// LocalNetwork is the range the IP scanner first offers: this machine's own
// network, a /24 at most, or "" when it has none.
func (l *Lifecycle) LocalNetwork() string {
	if p, ok := ipscan.LocalPrefix(); ok {
		return p.String()
	}
	return ""
}
