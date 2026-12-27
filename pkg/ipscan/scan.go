package ipscan

import (
	"context"
	"net/netip"
	"slices"
	"sync"
	"time"
)

// Request is a scan: the addresses, the TCP ports asked of each, how long a
// probe waits, and whether what answered is named and says what it is.
type Request struct {
	Addresses []netip.Addr
	Ports     []int
	// Timeout is how long an echo or a connection waits for its answer.
	Timeout time.Duration
	// Names asks reverse DNS for the hosts that answered, and the machine itself for one
	// the DNS does not know.
	Names bool
	// Services reads what each open port says of itself.
	Services bool
	// Workers is how many hosts are asked at once; 0 is DefaultWorkers.
	Workers int
}

// DefaultWorkers is how many hosts are asked at once.
const DefaultWorkers = 32

// maxSockets bounds the probes in flight across the hosts asked at once:
// each port of each host is a socket, and a soft limit of 256 open files is
// macOS's default.
const maxSockets = 192

// Timeout bounds.
const (
	MinTimeout = 100 * time.Millisecond
	MaxTimeout = 10 * time.Second
)

// Who gives a machine's name, when it is not the DNS: the machine itself.
const (
	ByNetBIOS = "NetBIOS"
	ByMDNS    = "mDNS"
)

// OwnName is what a machine says it is called.
type OwnName struct {
	Name string
	// Group is the workgroup or the domain a Windows machine says it is in.
	Group string
	By    string
}

// Host is an address that answered.
type Host struct {
	Addr netip.Addr `json:"-"`
	IP   string     `json:"ip"`
	// Echoed says an echo reply came back, in RTT, with the TTL it arrived
	// with; a host can answer a connection and refuse echoes.
	Echoed bool          `json:"echoed"`
	RTT    time.Duration `json:"rtt"`
	TTL    int           `json:"ttl,omitempty"`
	// Ports are those that accepted a connection.
	Ports []int  `json:"ports,omitempty"`
	Name  string `json:"name,omitempty"`
	// NamedBy is what gave the name when it is not the DNS, and Group the workgroup or
	// the domain the machine says it is in.
	NamedBy string `json:"namedBy,omitempty"`
	Group   string `json:"group,omitempty"`
	// Services are what the ports say, in their order.
	Services []Service `json:"services,omitempty"`
	// MAC is the link-layer address the system learnt for it, which it has
	// only for a host on one of its own links.
	MAC string `json:"mac,omitempty"`
}

// Report is what a scan found: the hosts that answered, in address order,
// how many addresses were asked, and whether it was stopped before the end.
type Report struct {
	Hosts   []Host `json:"hosts,omitempty"`
	Scanned int    `json:"scanned"`
	Total   int    `json:"total"`
	Stopped bool   `json:"stopped,omitempty"`
	// EchoError says why no echo could be sent at all — the system refusing
	// the socket — and the scan went on with the connections alone.
	EchoError string `json:"echoError,omitempty"`
}

// Answer is what a connection was answered with.
type Answer int

const (
	// Silent: nothing came back within the timeout, or the host is
	// unreachable.
	Silent Answer = iota
	// Refused: the host reset the connection, so it is there and the port
	// closed.
	Refused
	// Open: the connection was accepted.
	Open
)

// Echo is an echo request's outcome.
type Echo struct {
	Replied bool
	RTT     time.Duration
	TTL     int
}

// Probes are what a scan sends, which a test gives instead of the network.
type Probes interface {
	// Echo sends one echo request and waits up to timeout for the reply. An
	// error is one that will fail every address alike: the system refusing
	// the socket.
	Echo(ctx context.Context, addr netip.Addr, timeout time.Duration) (Echo, error)
	// Connect opens a TCP connection to the port, and closes it.
	Connect(ctx context.Context, addr netip.Addr, port int, timeout time.Duration) Answer
	// Name is the address's name by reverse DNS, "" for none.
	Name(ctx context.Context, addr netip.Addr) string
	// OwnName is what the machine says it is called, and Ask what one of its ports says.
	OwnName(ctx context.Context, addr netip.Addr) OwnName
	Ask(ctx context.Context, addr netip.Addr, port int) Service
	// Neighbours is the system's table of link-layer addresses, read after
	// the probes have filled it.
	Neighbours() map[netip.Addr]string
}

// nameTimeout bounds each reverse lookup, as the port map bounds its own.
const nameTimeout = 1500 * time.Millisecond

// Scan asks every address of the request. found is told each host as it
// answers and progress how many addresses have been asked, both from the
// scan's goroutines; either may be nil. A cancelled ctx stops the scan, and
// what answered until then is reported.
func Scan(ctx context.Context, req Request, probes Probes, found func(Host), progress func(done, total int)) Report {
	timeout := min(max(req.Timeout, MinTimeout), MaxTimeout)
	if req.Timeout == 0 {
		timeout = time.Second
	}
	workers := req.Workers
	if workers <= 0 {
		workers = DefaultWorkers
	}
	total := len(req.Addresses)
	rep := Report{Total: total}
	var (
		mu       sync.Mutex
		echoOff  bool
		sockets  = make(chan struct{}, maxSockets)
		next     = make(chan netip.Addr)
		wg       sync.WaitGroup
		finished int
	)
	echoDisabled := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return echoOff
	}
	probe := func(a netip.Addr) (Host, bool) {
		h := Host{Addr: a, IP: a.String()}
		var (
			pw      sync.WaitGroup
			hostMu  sync.Mutex
			answers bool
		)
		if !echoDisabled() {
			pw.Add(1)
			go func() {
				defer pw.Done()
				sockets <- struct{}{}
				e, err := probes.Echo(ctx, a, timeout)
				<-sockets
				hostMu.Lock()
				defer hostMu.Unlock()
				if err != nil {
					mu.Lock()
					if !echoOff {
						echoOff, rep.EchoError = true, err.Error()
					}
					mu.Unlock()
					return
				}
				if e.Replied {
					h.Echoed, h.RTT, h.TTL, answers = true, e.RTT, e.TTL, true
				}
			}()
		}
		for _, port := range req.Ports {
			pw.Add(1)
			go func() {
				defer pw.Done()
				sockets <- struct{}{}
				ans := probes.Connect(ctx, a, port, timeout)
				<-sockets
				hostMu.Lock()
				defer hostMu.Unlock()
				switch ans {
				case Open:
					h.Ports, answers = append(h.Ports, port), true
				case Refused:
					answers = true
				}
			}()
		}
		pw.Wait()
		if !answers || ctx.Err() != nil {
			return h, false
		}
		slices.Sort(h.Ports)
		if req.Names {
			nctx, cancel := context.WithTimeout(ctx, nameTimeout)
			h.Name = probes.Name(nctx, a)
			cancel()
			if h.Name == "" {
				own := probes.OwnName(ctx, a)
				h.Name, h.NamedBy, h.Group = own.Name, own.By, own.Group
			}
		}
		if req.Services && len(h.Ports) > 0 {
			h.Services = make([]Service, len(h.Ports))
			for i, port := range h.Ports {
				pw.Add(1)
				go func() {
					defer pw.Done()
					sockets <- struct{}{}
					h.Services[i] = probes.Ask(ctx, a, port)
					<-sockets
				}()
			}
			pw.Wait()
		}
		return h, true
	}
	for range min(workers, max(total, 1)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for a := range next {
				h, ok := probe(a)
				mu.Lock()
				if ctx.Err() == nil {
					finished++
				}
				done := finished
				if ok {
					rep.Hosts = append(rep.Hosts, h)
				}
				mu.Unlock()
				if ok && found != nil {
					found(h)
				}
				if progress != nil && ctx.Err() == nil {
					progress(done, total)
				}
			}
		}()
	}
feed:
	for _, a := range req.Addresses {
		select {
		case next <- a:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()
	rep.Scanned, rep.Stopped = finished, ctx.Err() != nil
	if len(rep.Hosts) > 0 {
		macs := probes.Neighbours()
		for i := range rep.Hosts {
			rep.Hosts[i].MAC = macs[rep.Hosts[i].Addr]
		}
	}
	slices.SortFunc(rep.Hosts, func(a, b Host) int { return a.Addr.Compare(b.Addr) })
	return rep
}
