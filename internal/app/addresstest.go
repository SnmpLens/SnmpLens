package app

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/dnscheck"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/snmpdiag"
	"SnmpLens/pkg/tlscheck"
)

// Everything about one address (design/network-list.md): each tool that applies to it asks what
// needs nothing from the person, all at once. The native window shows it a line a tool, and an
// AI agent is given the same (agenttests.go).

// AddressReport is what each tool said of one address, nil for what was not asked or has not answered yet.
type AddressReport struct {
	Target string `json:"target"`
	// Address is where a name was found, for what asks an address alone.
	Address string    `json:"address,omitempty"`
	At      time.Time `json:"at"`

	Name  *dnscheck.Report    `json:"name,omitempty"`
	Ping  *network.PingResult `json:"ping,omitempty"`
	Path  *network.PathReport `json:"path,omitempty"`
	Ports *ipscan.Report      `json:"ports,omitempty"`
	// TLS is the certificate of each port that has one, and no more of them than that.
	TLS  []tlscheck.Report `json:"tls,omitempty"`
	SNMP *snmpdiag.Report  `json:"snmp,omitempty"`
	Time *ntp.Report       `json:"time,omitempty"`
	DNS  *dnscheck.Report  `json:"dns,omitempty"`
	// Went are those that ended, and why one could not be asked.
	Went []AddressWent `json:"went,omitempty"`
}

// AddressWent is a tool that ended.
type AddressWent struct {
	Part  string `json:"part"`
	Error string `json:"error,omitempty"`
}

// Ended is what became of a part, nil while it goes on.
func (r *AddressReport) Ended(part string) *AddressWent {
	for i := range r.Went {
		if r.Went[i].Part == part {
			return &r.Went[i]
		}
	}
	return nil
}

// Up says that something answered there, whatever it was.
func (r *AddressReport) Up() bool {
	return r.Ping != nil && r.Ping.Received > 0 || r.Ports != nil && len(r.Ports.Hosts) > 0
}

// AddressPorts are those that say what a machine is: what the scanner asks first, the
// directories, the mail, the databases, and those of the other tools.
const AddressPorts = "21,22,23,25,53,80,110,135,139,143,389,443,445,465,515,587,631,636,853,993,995,1433,3306,3389,5060,5432,5900,8080,8443,9100"

// AddressTest is what is asked of an address.
type AddressTest struct {
	Host string
	// Device is the target it is, "" when it is none: nobody else is sent identifiers.
	Device string
	// Names has the routers on the way looked up by name, which are nobody the person named.
	Names bool
	// Reason is an error in the words of whoever asks.
	Reason func(error) string
}

// AskAddress has each tool ask, beside each other. Whoever is given a report may keep it: what
// is in it is not written again.
func AskAddress(ctx context.Context, tools NetTools, t AddressTest, said func(AddressReport)) AddressReport {
	host, device := t.Host, t.Device
	r := AddressReport{Target: host, At: time.Now()}
	var mu sync.Mutex
	var all sync.WaitGroup
	// where is the address of the host: what finds it first says so.
	where, once := make(chan string, 1), sync.Once{}
	at := func(address string) {
		if address, _ = netaddr.SplitTarget(address, 0); netaddr.IsIPLiteral(address) {
			once.Do(func() {
				mu.Lock()
				r.Address = address
				mu.Unlock()
				where <- address
			})
		}
	}
	at(host)
	each := func(part string, ask func() (func(), error)) {
		all.Go(func() {
			took, err := ask()
			mu.Lock()
			defer mu.Unlock()
			if ctx.Err() != nil {
				return // cut short, it would say that nothing answers where it had not ended asking
			}
			went := AddressWent{Part: part}
			if err != nil {
				went.Error = t.Reason(err)
			} else {
				took()
			}
			r.Went = append(slices.Clone(r.Went), went)
			said(r)
		})
	}
	var finders sync.WaitGroup
	finders.Add(2)
	each("name", func() (func(), error) {
		defer finders.Done()
		rep, err := tools.CheckDNS(ctx, dnscheck.Request{Name: host, Type: dnscheck.AllTypes}, func(dnscheck.Report) {})
		for _, typ := range []string{"A", "AAAA"} {
			for _, a := range rep.Answers {
				for _, rec := range a.Records {
					if rec.Type == typ {
						at(rec.Value)
					}
				}
			}
		}
		return func() { r.Name = &rep }, err
	})
	each("ping", func() (func(), error) {
		defer finders.Done()
		var tally network.PingTally
		var one sync.Mutex
		var failed string
		err := tools.Ping(ctx, network.PingOptions{Target: host, Count: 4, Interval: network.MinPingInterval, Timeout: 2 * time.Second, Size: network.DefaultPingSize}, func(p network.PingReply) {
			one.Lock()
			defer one.Unlock()
			if p.Status == network.PingFailed {
				failed = p.Err
				return
			}
			tally.Add(p)
			at(p.From)
		})
		one.Lock()
		defer one.Unlock()
		res := tally.Result(host)
		if err == nil && res.Sent == 0 && failed != "" {
			err = errors.New(failed)
		}
		return func() { r.Ping = &res }, err
	})
	each("path", func() (func(), error) {
		from, err := tools.From(ctx)
		if err != nil {
			return nil, err
		}
		if len(from.Path.Over) == 0 || from.Path.Over[0] == network.PathTCP {
			return nil, ErrNoAddress
		}
		q := network.PathRequest{Target: host, Over: from.Path.Over[0], Rounds: addressRounds, Every: time.Second, Names: t.Names}
		tally := network.NewPathTally(q)
		var one sync.Mutex
		err = tools.Path(ctx, q, func(n network.PathNews) {
			one.Lock()
			defer one.Unlock()
			tally.Take(n)
		})
		one.Lock()
		defer one.Unlock()
		rep := tally.Report()
		return func() { r.Path = &rep }, err
	})
	nowhere := make(chan struct{})
	go func() { finders.Wait(); close(nowhere) }()
	open := make(chan ipscan.Host, 1)
	each("ports", func() (func(), error) {
		defer close(open)
		var address string
		select {
		case address = <-where:
		case <-nowhere:
			select {
			case address = <-where:
			default:
				return nil, ErrNoAddress
			}
		}
		rep, err := tools.ScanIPs(ctx, IPScanRequest{Addresses: address, Ports: AddressPorts, Timeout: time.Second, Names: true, Services: true}, func(ipscan.Host) {}, func(int, int) {})
		if err == nil && len(rep.Hosts) > 0 {
			open <- rep.Hosts[0]
		}
		return func() { r.Ports = &rep }, err
	})
	each("tls", func() (func(), error) {
		list, err := certificates(ctx, tools, host, <-open)
		return func() { r.TLS = list }, err
	})
	each("snmp", func() (func(), error) {
		if device == "" {
			return func() {}, nil
		}
		rep, err := tools.DiagnoseSNMP(ctx, SNMPDiagnosis{Target: device, Whose: snmpdiag.WhoseOwn}, func(snmpdiag.Report) {})
		return func() { r.SNMP = &rep }, err
	})
	each("time", func() (func(), error) {
		rep, err := tools.AskTime(ctx, ntp.Request{Server: host, Readings: 2, Quick: true}, func(ntp.Report) {})
		return func() { r.Time = &rep }, err
	})
	each("dns", func() (func(), error) {
		rep, err := tools.CheckDNS(ctx, dnscheck.Request{Name: ".", Type: "NS", Servers: []string{host}, Examine: true}, func(dnscheck.Report) {})
		return func() { r.DNS = &rep }, err
	})
	all.Wait()
	return r
}

// addressRounds is how many times the way is followed: enough for its steps, and for no share of
// what is lost.
const addressRounds = 3

// addressTLSPorts is how many ports have their certificate read, at the most, and addressTLSAtOnce how
// many of them at once: a server refuses more than eight things at once of one person, and six
// others may be under way.
const (
	addressTLSPorts  = 4
	addressTLSAtOnce = 2
)

// certificates reads the certificate of each open port that has one, without the rest of what
// the tool asks. One that offers no TLS, on a port where it may, is not among them; the error
// is that of one that could not be asked, when none was read.
func certificates(ctx context.Context, tools NetTools, host string, h ipscan.Host) ([]tlscheck.Report, error) {
	var ports []tlscheck.Request
	add := func(port int, name string) {
		if len(ports) < addressTLSPorts {
			ports = append(ports, tlscheck.Request{Server: host, Port: port, Name: name})
		}
	}
	for _, s := range h.Services {
		if !s.TLS {
			continue
		}
		// An address has the certificate of a name: it is that one's, and not said to be
		// another's.
		name := ""
		if len(s.Names) > 0 && netaddr.IsIPLiteral(host) {
			if name = strings.Replace(s.Names[0], "*", "www", 1); netaddr.ValidTarget(name) != nil {
				name = ""
			}
		}
		add(s.Port, name)
	}
	for _, port := range h.Ports {
		if p := tlscheck.ByPort(port); p != tlscheck.Direct && !slices.ContainsFunc(ports, func(q tlscheck.Request) bool { return q.Port == port }) {
			add(port, "")
		}
	}
	found := make([]*tlscheck.Report, len(ports))
	failed := make([]error, len(ports))
	turn := make(chan struct{}, addressTLSAtOnce)
	var all sync.WaitGroup
	for i, q := range ports {
		all.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			ctx, enough := context.WithTimeout(ctx, 10*time.Second)
			defer enough()
			var one sync.Mutex
			keep := func(r tlscheck.Report) {
				one.Lock()
				defer one.Unlock()
				if r.Certificate != nil && found[i] == nil {
					found[i] = &r
					enough()
				}
			}
			r, err := tools.CheckTLS(ctx, q, keep)
			if err == nil {
				keep(r)
			} else if ctx.Err() == nil {
				failed[i] = err
			}
		})
	}
	all.Wait()
	var out []tlscheck.Report
	for _, r := range found {
		if r != nil {
			out = append(out, *r)
		}
	}
	if len(out) == 0 {
		return nil, cmp.Or(failed...)
	}
	return out, nil
}

// ErrNoAddress is a name that nobody has an address for, and a way that cannot be followed.
var ErrNoAddress = errors.New("this name has no address")
