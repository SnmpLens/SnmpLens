package app

import (
	"context"

	"SnmpLens/pkg/dnscheck"
)

// dnsTools look names up, and into who answers (design/advanced-tools.md).
type dnsTools interface {
	// CheckDNS asks for a name, and whatever else the request wants looked at. It gives what
	// it has so far whenever there is more, and ends with that when it is stopped.
	CheckDNS(ctx context.Context, q dnscheck.Request, said func(dnscheck.Report)) (dnscheck.Report, error)
}

func (ownTools) CheckDNS(ctx context.Context, q dnscheck.Request, said func(dnscheck.Report)) (dnscheck.Report, error) {
	return dnscheck.Check(ctx, q, said)
}

func (s serverTools) CheckDNS(ctx context.Context, q dnscheck.Request, said func(dnscheck.Report)) (dnscheck.Report, error) {
	return farReport(ctx, s.t, "TeamCheckDNS", q, said)
}
