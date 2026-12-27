package app

import (
	"context"
	"net/netip"
	"slices"
	"sync"
	"time"

	"SnmpLens/pkg/dhcp"
	"SnmpLens/pkg/ipscan"
)

// dhcpTools look for the DHCP servers of a network (design/advanced-tools.md).
type dhcpTools interface {
	// FindDHCP asks who gives addresses, on each network of the place it leaves from.
	FindDHCP(ctx context.Context, f dhcp.Find, said func(dhcp.Report)) (dhcp.Report, error)
}

func (ownTools) FindDHCP(ctx context.Context, f dhcp.Find, said func(dhcp.Report)) (dhcp.Report, error) {
	return f.Run(ctx, cardsOf, said)
}

// cardsOf are the MAC addresses this computer knows of others: an echo first, since an answer
// that was broadcast has the system learn nothing of who sent it.
func cardsOf(ctx context.Context, of []netip.Addr) map[netip.Addr]string {
	probes, err := ipscan.System()
	if err != nil {
		return nil
	}
	slices.SortFunc(of, netip.Addr.Compare)
	var wg sync.WaitGroup
	for _, a := range slices.Compact(of) {
		wg.Go(func() { _, _ = probes.Echo(ctx, a, time.Second) })
	}
	wg.Wait()
	return probes.Neighbours()
}

func (x *Answerer) TeamFindDHCP(ctx context.Context, f dhcp.Find, each func(dhcp.Report)) (dhcp.Report, error) {
	return anywhere(x, func() (dhcp.Report, error) { return ownTools{}.FindDHCP(ctx, f, each) })
}

func (s serverTools) FindDHCP(ctx context.Context, f dhcp.Find, said func(dhcp.Report)) (dhcp.Report, error) {
	return farReport(ctx, s.t, "TeamFindDHCP", f, said)
}
