package app

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/dnscheck"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/tlscheck"
)

// The network tests an agent may ask for, on a switch of their own (design/mcp.md, step 11).
// They send something to an address and not to a target, and what a device wrote steers the
// agent that reads it: each is held here to the granted targets, the reference servers and
// what the person listed, before anything is sent. What a test finds on its way, a page that
// sends elsewhere or a mail server, is said and not followed.
//
// They leave from this computer, in a team's window too: what they may reach is decided here.

const (
	AgentScanHosts   = 1024
	AgentScanPorts   = 100
	AgentPingMost    = 100
	AgentPathRounds  = 60
	agentPingLongest = 35 * time.Second // under what a call may take
	agentTestWait    = 3 * time.Second
	placesNamed      = 12 // in a refusal
)

// ErrTestsOff is a test while the person allows none.
var ErrTestsOff = errors.New("network tests by AI agents are switched off in SnmpLens: the person switches them on in SnmpLens, Settings > Agent")

// ErrOutside is a test of something the person did not list.
var ErrOutside = errors.New("not among what the network tests may reach")

// tested is where a test goes.
type tested struct {
	Host string
	Port int // that the text named, 0 for none
	// Device is the address of the granted target it is, "" for none.
	Device string
}

// allowedTests is what the person allows of the tests now.
type allowedTests struct {
	reach   agent.Reach
	places  []string
	devices []AgentDevice
}

func (r *AgentReader) allowedTests() (allowedTests, error) {
	acc, err := r.access()
	if err != nil {
		return allowedTests{}, err
	}
	if !acc.Tests {
		return allowedTests{}, ErrTestsOff
	}
	t := allowedTests{places: acc.Places}
	if t.devices, err = r.Devices(); err != nil {
		return t, err
	}
	d, err := r.a.readSettings()
	if err != nil {
		return t, err
	}
	refs := referencesOf(d)
	hosts := append(refs.TimeServers(), refs.DNSServers()...)
	for _, a := range refs.DHCPServers() {
		hosts = append(hosts, a.String())
	}
	for _, d := range t.devices {
		hosts = append(hosts, d.Address)
	}
	for i, h := range hosts {
		hosts[i], _ = netaddr.SplitTarget(h, 0)
	}
	t.reach = agent.ReachOf(t.places, hosts)
	return t, nil
}

// outside refuses something, and says what there is and who adds to it. What is refused is
// written down: a password that was before a machine's name is not repeated.
func (t allowedTests) outside(what string) error {
	list := ""
	if n := min(len(t.places), placesNamed); n > 0 {
		list = ", " + strings.Join(t.places[:n], ", ")
		if n < len(t.places) {
			list += fmt.Sprintf(" and %d others", len(t.places)-n)
		}
	}
	return fmt.Errorf("%s is %w, which are the granted targets, the reference servers%s: the person adds it in SnmpLens, Settings > Agent", cutQuoted(what), ErrOutside, list)
}

func cutQuoted(s string) string {
	s = netaddr.Pasted(s)
	if r := []rune(s); len(r) > 100 {
		s = string(r[:100]) + "…"
	}
	return strconv.Quote(s)
}

// host is where a test of what text names goes. The text a test is given back is the one that
// was looked for in the list.
func (t allowedTests) host(text string) (tested, error) {
	text = netaddr.Pasted(text)
	host, port := netaddr.SplitTarget(text, 0)
	out := tested{Port: port}
	for _, d := range t.devices {
		if d.Address == text {
			out.Host, _ = netaddr.SplitTarget(d.Address, 0)
			out.Device, out.Port = d.Address, 0 // that port is SNMP's
			return out, nil
		}
	}
	name, isHost := agent.HostName(host)
	if isHost && t.reach.Host(name) {
		out.Host = name
		// A link-local address is none without the interface it is on.
		if a, err := netip.ParseAddr(netaddr.NormaliseTarget(host)); err == nil {
			out.Host = a.Unmap().String()
		}
		at := func(d AgentDevice) bool {
			h, _ := netaddr.SplitTarget(d.Address, 0)
			h, _ = agent.HostName(h)
			return h == name
		}
		if i := slices.IndexFunc(t.devices, at); i >= 0 && !slices.ContainsFunc(t.devices[i+1:], at) {
			out.Device = t.devices[i].Address
		}
		return out, nil
	}
	labelled := func(d AgentDevice) bool { return d.Label != "" && strings.EqualFold(d.Label, text) }
	if i := slices.IndexFunc(t.devices, labelled); i >= 0 {
		if slices.ContainsFunc(t.devices[i+1:], labelled) {
			return out, fmt.Errorf("several targets are labelled %s: name one by its address", cutQuoted(text))
		}
		out.Host, _ = netaddr.SplitTarget(t.devices[i].Address, 0)
		out.Device, out.Port = t.devices[i].Address, 0
		return out, nil
	}
	return out, t.outside(text)
}

func (r *AgentReader) testOf(text string) (tested, error) {
	t, err := r.allowedTests()
	if err != nil {
		return tested{}, err
	}
	return t.host(text)
}

// whileAllowed has a test end as soon as the person switches the tests off: one goes on for
// minutes, and what it sends is what they no longer want sent.
func whileAllowed[T any](ctx context.Context, r *AgentReader, test func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		again := time.NewTicker(time.Second)
		defer again.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-again.C:
				if acc, err := r.access(); err != nil || !acc.Tests {
					cancel(ErrTestsOff)
					return
				}
			}
		}
	}()
	out, err := test(ctx)
	if errors.Is(context.Cause(ctx), ErrTestsOff) {
		var none T
		return none, ErrTestsOff
	}
	return out, err
}

// tried is a test that may outlive the question, as a map does.
func tried[T any](ctx context.Context, r *AgentReader, key string, fresh bool, test func(context.Context) (T, error)) (T, time.Time, error) {
	return scanned(ctx, &r.each, key, fresh, func(ctx context.Context) (T, error) { return whileAllowed(ctx, r, test) })
}

// asSaid is how an error is said in a report.
func asSaid(err error) string { return err.Error() }

// Ping sends o.Count echoes, or connections to o.Port, and gives what became of each.
func (r *AgentReader) Ping(ctx context.Context, target string, o network.PingOptions) (host string, replies []network.PingReply, all network.PingResult, err error) {
	at, err := r.testOf(target)
	if err != nil {
		return "", nil, all, err
	}
	o.Target = at.Host
	o.Count = min(max(o.Count, 1), AgentPingMost)
	o.Interval = min(max(o.Interval, network.MinPingInterval), max(agentPingLongest/time.Duration(o.Count), network.MinPingInterval))
	if o.Timeout == 0 {
		o.Timeout = 2 * time.Second
	}
	if o.Size == 0 {
		o.Size = network.DefaultPingSize
	}
	if err := o.Check(); err != nil {
		return "", nil, all, err
	}
	var mu sync.Mutex
	var tally network.PingTally
	_, err = whileAllowed(ctx, r, func(ctx context.Context) (any, error) {
		return nil, r.tools().Ping(ctx, o, func(p network.PingReply) {
			mu.Lock()
			defer mu.Unlock()
			replies = append(replies, p)
			tally.Add(p)
		})
	})
	if errors.Is(err, ErrTestsOff) {
		return "", nil, all, err
	}
	mu.Lock()
	defer mu.Unlock()
	return at.Host, slices.Clone(replies), tally.Result(at.Host), err
}

// TracePath follows the way to a host. The routers on it are not looked up by name: they are
// nobody the person listed.
func (r *AgentReader) TracePath(ctx context.Context, target string, q network.PathRequest) (network.PathReport, time.Time, error) {
	none := network.PathReport{}
	at, err := r.testOf(target)
	if err != nil {
		return none, time.Time{}, err
	}
	tools := r.tools()
	from, err := tools.From(ctx)
	if err != nil {
		return none, time.Time{}, err
	}
	if q.Over == "" && q.Port != 0 {
		q.Over = network.PathTCP
	}
	if q.Over == "" && len(from.Path.Over) > 0 {
		q.Over = from.Path.Over[0]
	}
	if !slices.Contains(from.Path.Over, q.Over) {
		return none, time.Time{}, fmt.Errorf("this computer cannot follow a path that way: it can over %s", strings.Join(from.Path.Over, ", "))
	}
	if q.Largest && !from.Path.Largest {
		return none, time.Time{}, errors.New("the largest packet that goes through cannot be looked for from this computer")
	}
	q.Target, q.Rounds, q.Every, q.Names = at.Host, min(max(q.Rounds, 1), AgentPathRounds), time.Second, false
	if err := q.Check(); err != nil {
		return none, time.Time{}, err
	}
	return tried(ctx, r, fmt.Sprintf("path %+v", q), true, func(ctx context.Context) (network.PathReport, error) {
		tally := network.NewPathTally(q)
		var mu sync.Mutex
		err := tools.Path(ctx, q, func(n network.PathNews) {
			mu.Lock()
			defer mu.Unlock()
			tally.Take(n)
		})
		mu.Lock()
		defer mu.Unlock()
		return tally.Report(), err
	})
}

// LookUp asks the system's DNS servers a name, or those given. Both are held to the list: the
// name is what leaves, and could carry anything out to whoever answers for it.
func (r *AgentReader) LookUp(ctx context.Context, name, typ string, servers []string) (dnscheck.Report, error) {
	var none dnscheck.Report
	t, err := r.allowedTests()
	if err != nil {
		return none, err
	}
	host, ok := agent.HostName(netaddr.Pasted(name))
	if !ok {
		return none, fmt.Errorf("%s is neither a name nor an address", cutQuoted(name))
	}
	if !t.reach.Name(host) {
		return none, t.outside(name)
	}
	q := dnscheck.Request{Name: host, Type: strings.ToUpper(strings.TrimSpace(typ)), Timeout: agentTestWait}
	if q.Type == "" {
		q.Type = dnscheck.AllTypes
	}
	for _, text := range servers {
		s, err := dnscheck.ParseServer(text)
		if err != nil {
			return none, fmt.Errorf("%s: %w", cutQuoted(text), err)
		}
		if at, ok := agent.HostName(s.Host); !ok || !t.reach.Host(at) {
			return none, t.outside(s.Host)
		}
		q.Servers = append(q.Servers, s.String())
	}
	return whileAllowed(ctx, r, func(ctx context.Context) (dnscheck.Report, error) {
		return r.tools().CheckDNS(ctx, q, func(dnscheck.Report) {})
	})
}

// CheckTLS looks at a TLS server: what q names beside it, the protocol and whom to ask for.
func (r *AgentReader) CheckTLS(ctx context.Context, server string, q tlscheck.Request) (tlscheck.Report, time.Time, error) {
	at, err := r.testOf(server)
	if err != nil {
		return tlscheck.Report{}, time.Time{}, err
	}
	q.Server, q.CA, q.Timeout = at.Host, "", agentTestWait
	if q.Port == 0 {
		q.Port = at.Port
	}
	return tried(ctx, r, fmt.Sprintf("tls %+v", q), true, func(ctx context.Context) (tlscheck.Report, error) {
		return r.tools().CheckTLS(ctx, q, func(tlscheck.Report) {})
	})
}

// AgentTime is what a time server said, in NTP and, when it was asked for, in NTS.
type AgentTime struct {
	ntp.Report
	Sealed *ntp.NTSReport
	// Err is why the NTS could not be tried.
	Err string
}

// CheckTime asks a time server. One that NTS sends to for the time is asked only when it is
// listed too.
func (r *AgentReader) CheckTime(ctx context.Context, server string, readings int, sealed bool) (AgentTime, time.Time, error) {
	t, err := r.allowedTests()
	if err != nil {
		return AgentTime{}, time.Time{}, err
	}
	at, err := t.host(server)
	if err != nil {
		return AgentTime{}, time.Time{}, err
	}
	q := ntp.Request{Server: at.Host, Port: at.Port, Readings: min(max(readings, 1), 16)}
	key := fmt.Sprintf("time %q %d %d %v", q.Server, q.Port, q.Readings, sealed)
	return tried(ctx, r, key, true, func(ctx context.Context) (out AgentTime, err error) {
		tools := r.tools()
		if out.Report, err = tools.AskTime(ctx, q, func(ntp.Report) {}); err != nil || !sealed {
			return out, err
		}
		rep, err := tools.CheckNTS(ctx, ntp.NTSRequest{Server: at.Host, Readings: 2, Follows: func(to string) bool {
			name, ok := agent.HostName(to)
			return ok && t.reach.Host(name)
		}}, func(ntp.NTSReport) {})
		if err != nil {
			out.Err = err.Error()
		} else {
			out.Sealed = &rep
		}
		return out, nil
	})
}

// ScanIPs looks for what answers in a range, all of which has to be listed. fresh scans again:
// the pages after the first are of one scan.
func (r *AgentReader) ScanIPs(ctx context.Context, addresses, ports string, fresh bool) (ipscan.Report, time.Time, error) {
	var none ipscan.Report
	t, err := r.allowedTests()
	if err != nil {
		return none, time.Time{}, err
	}
	addrs, err := ipscan.ParseRange(addresses)
	if err != nil {
		return none, time.Time{}, err
	}
	if len(addrs) > AgentScanHosts {
		return none, time.Time{}, fmt.Errorf("%d addresses are more than one scan takes: %d at most", len(addrs), AgentScanHosts)
	}
	list, err := ipscan.ParsePorts(ports)
	if err != nil {
		return none, time.Time{}, err
	}
	if len(list) > AgentScanPorts {
		return none, time.Time{}, fmt.Errorf("%d ports are more than one scan takes: %d at most", len(list), AgentScanPorts)
	}
	for _, a := range addrs {
		if name, _ := agent.HostName(a.String()); !t.reach.Host(name) {
			return none, time.Time{}, t.outside(a.String())
		}
	}
	return tried(ctx, r, fmt.Sprintf("ips %q %v", addrs, list), fresh, func(ctx context.Context) (ipscan.Report, error) {
		return r.tools().ScanIPs(ctx, IPScanRequest{Addresses: addresses, Ports: ports, Timeout: time.Second, Names: true, Services: true}, func(ipscan.Host) {}, func(int, int) {})
	})
}

// TestAddress asks of one address all that needs nothing from the person. A granted target is
// asked over SNMP too, as it is by its diagnostic.
func (r *AgentReader) TestAddress(ctx context.Context, target string) (AddressReport, time.Time, error) {
	at, err := r.testOf(target)
	if err != nil {
		return AddressReport{}, time.Time{}, err
	}
	if at.Device != "" {
		if err := r.openSecrets(); err != nil {
			return AddressReport{}, time.Time{}, err
		}
	}
	return tried(ctx, r, fmt.Sprintf("address %+v", at), true, func(ctx context.Context) (AddressReport, error) {
		rep := AskAddress(ctx, r.tools(), AddressTest{Host: at.Host, Device: at.Device, Reason: asSaid}, func(AddressReport) {})
		return rep, ctx.Err()
	})
}
