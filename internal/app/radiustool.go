package app

import (
	"context"

	"SnmpLens/pkg/radius"
)

// radiusTools try an account on a RADIUS server (design/advanced-tools.md), once a call. What
// is given to try it is in no report, and in nothing that is written.
type radiusTools interface {
	TryRADIUS(ctx context.Context, q radius.Request, said func(radius.Report)) (radius.Report, error)
}

func (ownTools) TryRADIUS(ctx context.Context, q radius.Request, said func(radius.Report)) (radius.Report, error) {
	return radius.Try(ctx, q, said)
}

func (x *Answerer) TeamTryRADIUS(ctx context.Context, q radius.Request, each func(radius.Report)) (radius.Report, error) {
	return anywhere(x, func() (radius.Report, error) { return ownTools{}.TryRADIUS(ctx, q, each) })
}

func (s serverTools) TryRADIUS(ctx context.Context, q radius.Request, said func(radius.Report)) (radius.Report, error) {
	return farReport(ctx, s.t, "TeamTryRADIUS", q, said)
}
