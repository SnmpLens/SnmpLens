package ipscan

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeNet is a network of a few hosts: who answers echoes, which ports each
// accepts or refuses, their names and their MACs.
type fakeNet struct {
	echo    map[string]time.Duration
	open    map[string][]int
	refuse  map[string]bool
	names   map[string]string
	macs    map[netip.Addr]string
	echoErr error
	// block holds every probe until the test's context ends.
	block bool

	mu       sync.Mutex
	asked    []string
	inFlight atomic.Int32
	peak     atomic.Int32
}

func (f *fakeNet) note(s string) {
	f.mu.Lock()
	f.asked = append(f.asked, s)
	f.mu.Unlock()
}

func (f *fakeNet) enter() func() {
	n := f.inFlight.Add(1)
	for {
		p := f.peak.Load()
		if n <= p || f.peak.CompareAndSwap(p, n) {
			break
		}
	}
	return func() { f.inFlight.Add(-1) }
}

func (f *fakeNet) Echo(ctx context.Context, a netip.Addr, timeout time.Duration) (Echo, error) {
	defer f.enter()()
	if f.block {
		<-ctx.Done()
		return Echo{}, nil
	}
	if f.echoErr != nil {
		return Echo{}, f.echoErr
	}
	if rtt, ok := f.echo[a.String()]; ok {
		return Echo{Replied: true, RTT: rtt, TTL: 64}, nil
	}
	return Echo{}, nil
}

func (f *fakeNet) Connect(ctx context.Context, a netip.Addr, port int, timeout time.Duration) Answer {
	defer f.enter()()
	if f.block {
		<-ctx.Done()
		return Silent
	}
	if slices.Contains(f.open[a.String()], port) {
		return Open
	}
	if f.refuse[a.String()] {
		return Refused
	}
	return Silent
}

func (f *fakeNet) Name(ctx context.Context, a netip.Addr) string {
	f.note("name " + a.String())
	return f.names[a.String()]
}

func (f *fakeNet) Neighbours() map[netip.Addr]string { return f.macs }

func lan() *fakeNet {
	return &fakeNet{
		echo:   map[string]time.Duration{"10.0.0.1": 2 * time.Millisecond, "10.0.0.3": 40 * time.Millisecond},
		open:   map[string][]int{"10.0.0.1": {443, 22}, "10.0.0.4": {80}},
		refuse: map[string]bool{"10.0.0.5": true},
		names:  map[string]string{"10.0.0.1": "core-sw-01", "10.0.0.4": "printer"},
		macs:   map[netip.Addr]string{netip.MustParseAddr("10.0.0.1"): "00:11:22:33:44:55"},
	}
}

// A host is there when it answers anything: an echo, a connection accepted,
// or one refused, since only a host sends the reset. Each is reported as it
// answers and then in address order, named and given its MAC; the silent are
// not reported, and only those that answered are looked up.
func TestAHostIsThereWhenItAnswersAnything(t *testing.T) {
	f := lan()
	var found []string
	var mu sync.Mutex
	var last [2]int
	rep := Scan(context.Background(), Request{
		Addresses: addrs("10.0.0.5", "10.0.0.4", "10.0.0.3", "10.0.0.2", "10.0.0.1"),
		Ports:     []int{22, 80, 443},
		Timeout:   time.Second,
		Names:     true,
	}, f, func(h Host) {
		mu.Lock()
		found = append(found, h.IP)
		mu.Unlock()
	}, func(done, total int) {
		mu.Lock()
		last = [2]int{max(last[0], done), total}
		mu.Unlock()
	})
	var ips []string
	for _, h := range rep.Hosts {
		ips = append(ips, h.IP)
	}
	if !slices.Equal(ips, []string{"10.0.0.1", "10.0.0.3", "10.0.0.4", "10.0.0.5"}) {
		t.Fatalf("reported %v", ips)
	}
	slices.Sort(found)
	if !slices.Equal(found, ips) {
		t.Errorf("told as they answered: %v", found)
	}
	if rep.Scanned != 5 || rep.Total != 5 || rep.Stopped || last != [2]int{5, 5} {
		t.Errorf("scanned %d of %d, stopped %v; progress %v", rep.Scanned, rep.Total, rep.Stopped, last)
	}
	core := rep.Hosts[0]
	if !core.Echoed || core.RTT != 2*time.Millisecond || core.TTL != 64 || !slices.Equal(core.Ports, []int{22, 443}) ||
		core.Name != "core-sw-01" || core.MAC != "00:11:22:33:44:55" {
		t.Errorf("the core: %+v", core)
	}
	if p := rep.Hosts[2]; p.Echoed || !slices.Equal(p.Ports, []int{80}) || p.Name != "printer" {
		t.Errorf("the printer, which refuses echoes: %+v", p)
	}
	if r := rep.Hosts[3]; r.Echoed || len(r.Ports) != 0 {
		t.Errorf("the host refusing every port: %+v", r)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if slices.Contains(f.asked, "name 10.0.0.2") || len(f.asked) != 4 {
		t.Errorf("looked up %v", f.asked)
	}
}

// A system that refuses the echo's socket is said once, and the scan goes on
// with the connections alone rather than finding nothing.
func TestAScanGoesOnWithoutEchoes(t *testing.T) {
	f := lan()
	f.echoErr = errors.New("socket: permission denied")
	rep := Scan(context.Background(), Request{Addresses: addrs("10.0.0.1", "10.0.0.3", "10.0.0.4"), Ports: []int{22, 80}}, f, nil, nil)
	if rep.EchoError != "socket: permission denied" {
		t.Errorf("the echo's error: %q", rep.EchoError)
	}
	if len(rep.Hosts) != 2 || rep.Hosts[0].IP != "10.0.0.1" || rep.Hosts[1].IP != "10.0.0.4" {
		t.Errorf("found %+v", rep.Hosts)
	}
}

// Stopped, a scan says so and reports what answered until then; it does not
// wait for the probes in flight to time out.
func TestAStoppedScanReportsWhatItFound(t *testing.T) {
	f := lan()
	f.block = true
	ctx, cancel := context.WithCancel(context.Background())
	list, _ := ParseRange("10.0.0.0/24")
	done := make(chan Report)
	go func() { done <- Scan(ctx, Request{Addresses: list, Ports: []int{22}, Timeout: time.Hour}, f, nil, nil) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case rep := <-done:
		if !rep.Stopped || rep.Scanned != 0 || len(rep.Hosts) != 0 || rep.Total != 254 {
			t.Errorf("stopped: %+v", rep)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the scan did not stop")
	}
}

// The probes in flight are bounded, whatever the hosts and ports asked: each
// is a socket.
func TestTheProbesInFlightAreBounded(t *testing.T) {
	f := &fakeNet{}
	list, _ := ParseRange("10.0.0.0/22")
	ports, _ := ParsePorts("1-40")
	Scan(context.Background(), Request{Addresses: list, Ports: ports, Workers: 64}, slowNet{f}, nil, nil)
	if p := f.peak.Load(); p > maxSockets || p < maxSockets/2 {
		t.Errorf("at most %d probes in flight, and %d were", maxSockets, p)
	}
}

// slowNet takes a moment over each probe, so that they overlap.
type slowNet struct{ *fakeNet }

func (s slowNet) Echo(ctx context.Context, a netip.Addr, timeout time.Duration) (Echo, error) {
	defer s.enter()()
	time.Sleep(time.Millisecond)
	return Echo{}, nil
}

func (s slowNet) Connect(ctx context.Context, a netip.Addr, port int, timeout time.Duration) Answer {
	defer s.enter()()
	time.Sleep(time.Millisecond)
	return Silent
}
