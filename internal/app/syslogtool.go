package app

import (
	"context"

	"SnmpLens/pkg/syslog"
)

// syslogTools try a syslog collector (design/advanced-tools.md). Hearing what devices send is
// this computer's alone, and asks nothing of a server.
type syslogTools interface {
	// TrySyslog sends a collector lines that say they are a test.
	TrySyslog(ctx context.Context, t syslog.Try, said func(syslog.TryReport)) (syslog.TryReport, error)
}

func (ownTools) TrySyslog(ctx context.Context, t syslog.Try, said func(syslog.TryReport)) (syslog.TryReport, error) {
	return t.Run(ctx, said)
}

func (x *Answerer) TeamTrySyslog(ctx context.Context, t syslog.Try, each func(syslog.TryReport)) (syslog.TryReport, error) {
	return anywhere(x, func() (syslog.TryReport, error) { return ownTools{}.TrySyslog(ctx, t, each) })
}

func (s serverTools) TrySyslog(ctx context.Context, t syslog.Try, said func(syslog.TryReport)) (syslog.TryReport, error) {
	return farReport(ctx, s.t, "TeamTrySyslog", t, said)
}
