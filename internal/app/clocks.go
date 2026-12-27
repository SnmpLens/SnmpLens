package app

import (
	"context"
	"fmt"
	"time"

	"SnmpLens/pkg/clocks"
)

// ReadClock asks a device what time it is, with its own identifiers, and how it
// keeps it. The time is compared with this computer's clock, asked in a request of
// its own so that nothing else is waited for in between. What was read before an
// error comes back with it, and nothing is written.
func (l *Lifecycle) ReadClock(ctx context.Context, device string) (*clocks.Clock, error) {
	req, err := l.a.snmpRequest(targetIdentity(l.a.loadSettings(), device), []string{device})
	if err != nil {
		return nil, err
	}
	asked := time.Now()
	next, err := l.a.snmpClient.NextOf(ctx, req, clocks.First)
	received := time.Now()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", device, err)
	}
	answers := make([]*clocks.Answer, len(next))
	for i, r := range next {
		if r == nil {
			continue
		}
		answers[i] = &clocks.Answer{OID: r.Oid}
		if p, ok := r.PDU(); ok {
			answers[i].Octets, _ = p.Value.([]byte)
		}
	}
	c, roots := clocks.Read(answers, asked, received)
	if len(roots) == 0 {
		return c, nil
	}
	w, err := l.a.walkOf(ctx, req, roots)
	c.Keep(w)
	if err != nil {
		return c, fmt.Errorf("%s: %w", device, err)
	}
	return c, nil
}
