package app

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"sync"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/ntp"
)

// The tools of the Network tab leaving from the server, which is where the devices are
// reached from: a window may be at the other end of the world.
//
// Everybody has it ping the devices they see. What leaves for anywhere else is an
// operator's, who sees every target, and is written in the record (internal/server).

// toolsEach is how many of them one person may have under way at once, from all their
// computers together: a scan of a network holds hundreds of connections open, and one at a
// time is enough of those.
const (
	toolsEach = 8
	scansEach = 1
)

// underWay counts what is, by whose it is.
type underWay struct {
	mu sync.Mutex
	of map[string]int
}

// begin is one more, until end is called: refused past most of them.
func (u *underWay) begin(whose string, most int) (end func(), err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.of[whose] >= most {
		return nil, team.Busy
	}
	if u.of == nil {
		u.of = map[string]int{}
	}
	u.of[whose]++
	return func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.of[whose]--; u.of[whose] == 0 {
			delete(u.of, whose)
		}
	}, nil
}

// hostOf is what a target is on the network, without the port it names.
func hostOf(address string) string {
	if ip := literalHost(address); ip != "" {
		return ip
	}
	host, _ := netaddr.SplitTarget(address, 0)
	return strings.ToLower(host)
}

// Reaches says that a target of the list is at an address, whatever port either names.
func (b *TargetBook) Reaches(address string) bool {
	host := hostOf(address)
	return slices.ContainsFunc(b.List, func(t Target) bool { return hostOf(t.Address) == host })
}

// --- The server's side ---

// toDevice lets this person have something leave for a device they see.
func (x *Answerer) toDevice(address string) (end func(), err error) {
	d, err := x.t.a.readSettings()
	if err != nil {
		return nil, err
	}
	b, sees := readTargetBook(d), x.seesOf(d)
	b.List = slices.DeleteFunc(b.List, func(t Target) bool { return !sees[t.Address] })
	if !b.Reaches(address) {
		return nil, team.NotListed
	}
	return x.t.tools.begin(x.who().Name, toolsEach)
}

// anywhere lets them have something leave for any address: somebody held to some groups of
// targets is answered of those and of nothing else.
func (x *Answerer) anywhere() (end func(), err error) {
	if x.scope() != nil {
		return nil, team.NotYours
	}
	return x.t.tools.begin(x.who().Name, toolsEach)
}

// DevicePing sends echoes to a device for whoever sees it, and tries its ports for an operator:
// which are open is not something a device says of itself.
func (x *Answerer) DevicePing(ctx context.Context, o network.PingOptions, each func(network.PingReply)) error {
	if o.Port != 0 && !x.who().Role.Covers(accounts.Operator) {
		return team.NotYours
	}
	end, err := x.toDevice(o.Target)
	if err != nil {
		return err
	}
	defer end()
	return ownTools{}.Ping(ctx, o, each)
}

func (x *Answerer) TeamPing(ctx context.Context, o network.PingOptions, each func(network.PingReply)) error {
	end, err := x.anywhere()
	if err != nil {
		return err
	}
	defer end()
	return ownTools{}.Ping(ctx, o, each)
}

// DeviceTrace gives the routers on the way to a device: other people's devices, which are
// not for somebody held to some groups.
func (x *Answerer) DeviceTrace(ctx context.Context, target string, each func(network.TracerouteHop)) error {
	if x.scope() != nil {
		return team.NotYours
	}
	end, err := x.toDevice(target)
	if err != nil {
		return err
	}
	defer end()
	return ownTools{}.Trace(ctx, target, each)
}

func (x *Answerer) TeamTrace(ctx context.Context, target string, each func(network.TracerouteHop)) error {
	end, err := x.anywhere()
	if err != nil {
		return err
	}
	defer end()
	return ownTools{}.Trace(ctx, target, each)
}

// scanning is one more of this person's scans.
func (x *Answerer) scanning() (end func(), err error) {
	if x.scope() != nil {
		return nil, team.NotYours
	}
	return x.t.tools.begin("scan "+x.who().Name, scansEach)
}

func (x *Answerer) TeamScan(ctx context.Context, req IPScanRequest, tell func(team.ScanNews)) (ipscan.Report, error) {
	end, err := x.scanning()
	if err != nil {
		return ipscan.Report{}, err
	}
	defer end()
	said := &news[team.ScanNews]{tell: tell}
	defer said.end()
	return ownTools{}.ScanIPs(ctx, req, func(h ipscan.Host) {
		said.add(func(n *team.ScanNews) { n.Found = append(n.Found, h) })
	}, func(done, total int) {
		said.add(func(n *team.ScanNews) { n.Done, n.Total = max(n.Done, done), total })
	})
}

// TeamTry asks the machines around a switch of a map whether they are there.
func (x *Answerer) TeamTry(ctx context.Context, addresses []string, found func(ipscan.Host)) error {
	end, err := x.scanning()
	if err != nil {
		return err
	}
	defer end()
	if len(addresses) > ipscan.MaxHosts {
		return errAskedMuch
	}
	list := make([]netip.Addr, len(addresses))
	for i, a := range addresses {
		if list[i], err = netip.ParseAddr(a); err != nil {
			return err
		}
	}
	return x.t.a.place().try(ctx, list, found)
}

func (x *Answerer) TeamAskTime(ctx context.Context, q ntp.Request, each func(ntp.Report)) (ntp.Report, error) {
	return anywhere(x, func() (ntp.Report, error) { return ownTools{}.AskTime(ctx, q, each) })
}

func (x *Answerer) TeamCheckNTS(ctx context.Context, q ntp.NTSRequest, each func(ntp.NTSReport)) (ntp.NTSReport, error) {
	return anywhere(x, func() (ntp.NTSReport, error) { return ownTools{}.CheckNTS(ctx, q, each) })
}

// TeamLoadTime is an administrator's: what it may load is what is near the server.
func (x *Answerer) TeamLoadTime(ctx context.Context, l ntp.Load, each func(ntp.LoadReport)) (ntp.LoadReport, error) {
	return anywhere(x, func() (ntp.LoadReport, error) { return ownTools{}.LoadTime(ctx, l, each) })
}

func anywhere[T any](x *Answerer, do func() (T, error)) (T, error) {
	end, err := x.anywhere()
	if err != nil {
		var none T
		return none, err
	}
	defer end()
	return do()
}

func (x *Answerer) TeamWake(ctx context.Context, mac, to string) ([]string, error) {
	end, err := x.anywhere()
	if err != nil {
		return nil, err
	}
	defer end()
	return ownTools{}.Wake(ctx, mac, to)
}

// TeamTools is the computer they leave from. The network it is on is no device of those
// somebody held to some groups sees.
func (x *Answerer) TeamTools(ctx context.Context) (ToolsComputer, error) {
	c, err := ownTools{}.From(ctx)
	if x.scope() != nil {
		c.Network = ""
	}
	return c, err
}

// TeamNames has the server's DNS asked for the names of what is plugged into the switches. For
// a reader, of the addresses of a network of one's own: anywhere else, the question goes to
// whoever has the address.
func (x *Answerer) TeamNames(ctx context.Context, ips []string, tell func(map[string][]string)) error {
	end, err := x.anywhere()
	if err != nil {
		return err
	}
	defer end()
	if len(ips) > maxNamesLooked {
		return errAskedMuch
	}
	said := &news[map[string][]string]{tell: tell}
	defer said.end()
	each := func(ip string, names []string) {
		said.add(func(n *map[string][]string) {
			if *n == nil {
				*n = map[string][]string{}
			}
			(*n)[ip] = names
		})
	}
	if !x.who().Role.Covers(accounts.Operator) {
		ips = slices.DeleteFunc(ips, func(ip string) bool {
			a, err := netip.ParseAddr(ip)
			if err == nil && ownNetwork(a.Unmap()) {
				return false
			}
			each(ip, nil)
			return true
		})
	}
	x.t.a.place().names(ctx, ips, each)
	return nil
}

var shared = netip.MustParsePrefix("100.64.0.0/10")

// ownNetwork says that an address is of a network that is nobody else's.
func ownNetwork(a netip.Addr) bool {
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || shared.Contains(a)
}

// --- A window's ---

// serverTools leave from the server.
type serverTools struct{ t *teamWindow }

// of is what a tool is called for an address: a device's, for one of those this person
// sees.
func (s serverTools) of(tool, address string) string {
	if d, err := s.t.a.readSettings(); err == nil && readTargetBook(d).Reaches(address) {
		return "Device" + tool
	}
	return "Team" + tool
}

// orStopped is an error, unless whoever asked put an end to it.
func orStopped(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func (s serverTools) Ping(ctx context.Context, o network.PingOptions, each func(network.PingReply)) error {
	return orStopped(ctx, s.t.Call(ctx, parted(each), s.of("Ping", o.Target), []any{o}))
}

func (s serverTools) Trace(ctx context.Context, target string, each func(network.TracerouteHop)) error {
	return orStopped(ctx, s.t.Call(ctx, parted(each), s.of("Trace", target), []any{target}))
}

// addressed are hosts as they came: an address is said once, as a text.
func addressed(hosts []ipscan.Host) []ipscan.Host {
	for i := range hosts {
		hosts[i].Addr, _ = netip.ParseAddr(hosts[i].IP)
	}
	return hosts
}

// ScanIPs answers a scan that was stopped with what it had found by then, which is all
// there is of it: the server says how it ended to nobody any more.
func (s serverTools) ScanIPs(ctx context.Context, req IPScanRequest, found func(ipscan.Host), progress func(done, total int)) (ipscan.Report, error) {
	var mu sync.Mutex
	so := ipscan.Report{Stopped: true}
	var out ipscan.Report
	err := s.t.Call(ctx, parted(func(n team.ScanNews) {
		mu.Lock()
		so.Hosts = append(so.Hosts, addressed(n.Found)...)
		so.Scanned, so.Total = max(so.Scanned, n.Done), max(so.Total, n.Total)
		mu.Unlock()
		for _, h := range n.Found {
			found(h)
		}
		if n.Total > 0 {
			progress(n.Done, n.Total)
		}
	}), "TeamScan", []any{req}, &out)
	if ctx.Err() != nil {
		mu.Lock()
		defer mu.Unlock()
		so.Hosts = slices.Clone(so.Hosts)
		slices.SortFunc(so.Hosts, func(a, b ipscan.Host) int { return a.Addr.Compare(b.Addr) })
		return so, nil
	}
	out.Hosts = addressed(out.Hosts)
	return out, err
}

func (s serverTools) Wake(ctx context.Context, mac, to string) (sent []string, err error) {
	err = s.t.Call(ctx, nil, "TeamWake", []any{mac, to}, &sent)
	return sent, err
}

func (s serverTools) AskTime(ctx context.Context, q ntp.Request, said func(ntp.Report)) (ntp.Report, error) {
	return farReport(ctx, s.t, "TeamAskTime", q, said)
}

func (s serverTools) CheckNTS(ctx context.Context, q ntp.NTSRequest, said func(ntp.NTSReport)) (ntp.NTSReport, error) {
	return farReport(ctx, s.t, "TeamCheckNTS", q, said)
}

func (s serverTools) LoadTime(ctx context.Context, l ntp.Load, said func(ntp.LoadReport)) (ntp.LoadReport, error) {
	return farReport(ctx, s.t, "TeamLoadTime", l, said)
}

// farReport is one the server makes. Stopped, it ends with the last it said, as here.
func farReport[Q, R any](ctx context.Context, t *teamWindow, method string, q Q, said func(R)) (R, error) {
	var mu sync.Mutex
	var out, last R
	err := t.Call(ctx, parted(func(r R) {
		mu.Lock()
		last = r
		mu.Unlock()
		if said != nil {
			said(r)
		}
	}), method, []any{q}, &out)
	if ctx.Err() != nil {
		mu.Lock()
		defer mu.Unlock()
		return last, nil
	}
	return out, err
}

func (s serverTools) From(ctx context.Context) (out ToolsComputer, err error) {
	err = s.t.Call(ctx, nil, "TeamTools", nil, &out)
	return out, err
}

func (t *teamWindow) try(ctx context.Context, addresses []netip.Addr, found func(ipscan.Host)) error {
	list := make([]string, len(addresses))
	for i, a := range addresses {
		list[i] = a.String()
	}
	return orStopped(ctx, t.Call(ctx, parted(func(h ipscan.Host) { found(addressed([]ipscan.Host{h})[0]) }), "TeamTry", []any{list}))
}

// names are the server's to ask for, whose DNS knows its networks. Somebody held to some
// groups asks their own: what the others' devices are called is not said to them.
func (t *teamWindow) names(ctx context.Context, ips []string, each func(ip string, names []string)) {
	if t.person().Scoped() {
		lookNames(ctx, ips, each)
		return
	}
	_ = t.Call(ctx, parted(func(some map[string][]string) {
		for ip, names := range some {
			each(ip, names)
		}
	}), "TeamNames", []any{ips})
}
