package app

import (
	"context"

	"SnmpLens/pkg/tlscheck"
)

// tlsTools look at what a server offers in TLS (design/advanced-tools.md).
type tlsTools interface {
	// CheckTLS looks at one server: its certificate, given as soon as it is there, then the
	// versions and the ciphers it accepts. Stopped, it ends with what it has.
	CheckTLS(ctx context.Context, q tlscheck.Request, said func(tlscheck.Report)) (tlscheck.Report, error)
}

func (ownTools) CheckTLS(ctx context.Context, q tlscheck.Request, said func(tlscheck.Report)) (tlscheck.Report, error) {
	return tlscheck.Check(ctx, q, said)
}

func (s serverTools) CheckTLS(ctx context.Context, q tlscheck.Request, said func(tlscheck.Report)) (tlscheck.Report, error) {
	return farReport(ctx, s.t, "TeamCheckTLS", q, said)
}

func (x *Answerer) TeamCheckTLS(ctx context.Context, q tlscheck.Request, each func(tlscheck.Report)) (tlscheck.Report, error) {
	return anywhere(x, func() (tlscheck.Report, error) { return ownTools{}.CheckTLS(ctx, q, each) })
}
