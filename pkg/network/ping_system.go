//go:build !js

package network

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"time"

	probing "github.com/prometheus-community/pro-bing"

	"SnmpLens/pkg/netaddr"
)

// PingLive pings as the options say and gives each echo's fate to each as it
// is known, one call at a time: answered when its reply comes, lost when its
// timeout passes first, failed when it could not leave. Stopping the context
// ends the ping, and what was still in flight is not reported. A failure to
// ping at all — a name that does not resolve, a system that refuses the
// socket — is the error; an echo that fails is a reply.
func PingLive(ctx context.Context, o PingOptions, each func(PingReply)) (PingResult, error) {
	// A target that names its SNMP port ("10.0.0.5:1161") is still that host.
	target, _ := netaddr.SplitTarget(o.Target, 0)
	if err := netaddr.ValidTarget(target); err != nil {
		return PingResult{Target: target}, err
	}
	if err := o.Check(); err != nil {
		return PingResult{Target: target}, err
	}
	var (
		mu    sync.Mutex
		tally PingTally
	)
	report := func(r PingReply) {
		mu.Lock()
		defer mu.Unlock()
		tally.Add(r)
		if each != nil {
			each(r)
		}
	}
	var err error
	if o.Port > 0 {
		err = connectPing(ctx, o, target, report)
	} else {
		err = echoPing(ctx, o, target, report)
	}
	mu.Lock()
	defer mu.Unlock()
	return tally.Result(target), err
}

// echoPing sends ICMP echoes through pro-bing, which reaches each system
// without the rights a raw socket needs. pro-bing knows one deadline for the
// whole ping; each echo's is kept here, so a lost echo is said when its time
// is up and not when the ping ends.
func echoPing(ctx context.Context, o PingOptions, target string, report func(PingReply)) error {
	p, err := probing.NewPinger(target)
	if err != nil {
		return fmt.Errorf("resolve target: %w", err)
	}
	p.SetLogger(probing.NoopLogger{})
	p.RecordRtts = false
	p.Size, p.Interval = o.Size, o.Interval
	p.Count = o.Count
	if o.Count == 0 {
		p.Count = -1
	}
	// pro-bing stops at its own deadline; the echoes end the ping before it.
	p.Timeout = 365 * 24 * time.Hour
	if o.Count > 0 {
		p.Timeout = time.Duration(o.Count)*o.Interval + o.Timeout + 10*time.Second
	}
	if o.DontFragment {
		p.SetDoNotFragment(true)
	}
	// Windows answers echoes through its ICMP API, which pro-bing reaches in
	// its privileged mode, without the rights the name suggests.
	if runtime.GOOS == "windows" {
		p.SetPrivileged(true)
	}
	from := p.IPAddr().String()

	type flight struct {
		n     int
		timer *time.Timer
	}
	var (
		mu       sync.Mutex
		pending  = map[int]flight{} // by pro-bing's sequence, which wraps at 65536
		sent     int                // echoes sent or failed, numbered from 1
		settled  int
		over     bool
		finished = make(chan struct{})
	)
	// done ends a counted ping once every echo has a fate; mu is held.
	done := func() {
		if o.Count > 0 && sent >= o.Count && settled == sent && !over {
			over = true
			close(finished)
		}
	}
	p.OnSend = func(pkt *probing.Packet) {
		mu.Lock()
		defer mu.Unlock()
		if over || (o.Count > 0 && sent >= o.Count) {
			return
		}
		sent++
		n, seq := sent, pkt.Seq
		pending[seq] = flight{n: n, timer: time.AfterFunc(o.Timeout, func() {
			mu.Lock()
			defer mu.Unlock()
			if f, ok := pending[seq]; ok && f.n == n && !over {
				delete(pending, seq)
				settled++
				report(PingReply{Seq: n, Status: PingLost})
				done()
			}
		})}
	}
	// A send that fails is not counted by pro-bing, which sends the same
	// sequence again at the next interval: each attempt is an echo here.
	p.OnSendError = func(_ *probing.Packet, err error) {
		mu.Lock()
		defer mu.Unlock()
		if over || (o.Count > 0 && sent >= o.Count) {
			return
		}
		sent++
		settled++
		report(PingReply{Seq: sent, Status: PingFailed, TooBig: tooBig(err), Err: sendError(err)})
		done()
	}
	p.OnRecv = func(pkt *probing.Packet) {
		mu.Lock()
		defer mu.Unlock()
		f, ok := pending[pkt.Seq]
		if !ok || over {
			return // late, after its echo was said to be lost
		}
		f.timer.Stop()
		delete(pending, pkt.Seq)
		settled++
		r := PingReply{Seq: f.n, Status: PingAnswered, From: from, RttMs: millis(pkt.Rtt), TTL: pkt.TTL, Bytes: pkt.Nbytes}
		if pkt.IPAddr != nil {
			r.From = pkt.IPAddr.String()
		}
		report(r)
		done()
	}
	go func() {
		select {
		case <-finished:
			p.Stop()
		case <-ctx.Done():
		}
	}()
	err = p.RunWithContext(ctx)
	mu.Lock()
	if !over {
		over = true
		close(finished)
	}
	for _, f := range pending {
		f.timer.Stop()
	}
	attempted := sent > 0
	mu.Unlock()
	// A stop is not a failure, nor is a first echo that could not leave:
	// pro-bing gives up there, and the echo's reply says why.
	if err != nil && (ctx.Err() != nil || attempted) {
		return nil
	}
	return netaddr.EchoError(err)
}

// connectPing times TCP connections, one an interval after the last began:
// accepted is answered, reset is refused — the host is there and the port
// closed —, and silence until the timeout is lost.
func connectPing(ctx context.Context, o PingOptions, target string, report func(PingReply)) error {
	ip, err := net.ResolveIPAddr("ip", target)
	if err != nil {
		return fmt.Errorf("resolve target: %w", err)
	}
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(o.Port))
	for n := 1; o.Count == 0 || n <= o.Count; n++ {
		start := time.Now()
		d := net.Dialer{Timeout: o.Timeout}
		c, err := d.DialContext(ctx, "tcp", addr)
		rtt := millis(time.Since(start))
		if ctx.Err() != nil {
			if c != nil {
				c.Close()
			}
			return nil
		}
		r := PingReply{Seq: n, From: ip.String()}
		switch {
		case err == nil:
			c.Close()
			r.Status, r.RttMs = PingAnswered, rtt
		case netaddr.Refused(err):
			r.Status, r.RttMs = PingRefused, rtt
		case timedOut(err):
			r.Status, r.From = PingLost, ""
		default:
			r.Status, r.From, r.Err = PingFailed, "", sendError(err)
		}
		report(r)
		if o.Count > 0 && n == o.Count {
			break
		}
		if wait := o.Interval - time.Since(start); wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return nil
			case <-t.C:
			}
		}
	}
	return nil
}

func timedOut(err error) bool {
	var ne net.Error
	return errors.Is(err, os.ErrDeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
}

// tooBig says the system would not send an echo unfragmented.
func tooBig(err error) bool { return errors.Is(err, syscall.EMSGSIZE) }

// sendError is what the system said, without the operation and the
// addresses net wraps it in: "message too long", "network is unreachable".
func sendError(err error) string {
	var se *os.SyscallError
	if errors.As(err, &se) {
		return se.Err.Error()
	}
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Err != nil {
		return oe.Err.Error()
	}
	return err.Error()
}

func millis(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
