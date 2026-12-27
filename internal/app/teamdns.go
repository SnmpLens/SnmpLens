package app

import (
	"context"
	"errors"
	"fmt"

	"SnmpLens/pkg/dnscheck"
	"SnmpLens/pkg/network"
)

func (x *Answerer) TeamCheckDNS(ctx context.Context, q dnscheck.Request, each func(dnscheck.Report)) (dnscheck.Report, error) {
	return anywhere(x, func() (dnscheck.Report, error) { return ownTools{}.CheckDNS(ctx, q, each) })
}

// TeamLookUp is what a window from before TeamCheckDNS asks. It goes when team.Number changes.
func (x *Answerer) TeamLookUp(ctx context.Context, q network.DNSQuery) (network.DNSAnswer, error) {
	ask := dnscheck.Request{Name: q.Name, Type: q.Type}
	if q.Server != "" {
		ask.Servers = []string{q.Server}
	}
	rep, err := x.TeamCheckDNS(ctx, ask, nil)
	if err != nil {
		return network.DNSAnswer{}, err
	}
	if ctx.Err() != nil {
		return network.DNSAnswer{}, ctx.Err()
	}
	a := rep.Main(rep.Types[0])
	if a == nil {
		return network.DNSAnswer{}, errors.New("no DNS server answered")
	}
	if a.Code == "" {
		return network.DNSAnswer{}, fmt.Errorf("no DNS server answered: %s", a.Detail)
	}
	return network.DNSAnswer{Question: rep.Asked, Type: a.Type, Server: a.Address, Code: a.Code, Authoritative: a.Authoritative,
		TCP: a.Over == dnscheck.OverTCP, Truncated: a.Cut, Records: lookedUp(a.Records), Authority: lookedUp(a.Authority), Took: a.Took}, nil
}

func lookedUp(records []dnscheck.Record) []network.DNSRecord {
	out := make([]network.DNSRecord, len(records))
	for i, r := range records {
		out[i] = network.DNSRecord{Name: r.Name, Type: r.Type, TTL: r.TTL, Value: r.Value}
	}
	return out
}
