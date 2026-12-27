package ntp

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"SnmpLens/pkg/certificate"
	"SnmpLens/pkg/moment"
	"SnmpLens/pkg/netaddr"
)

// answerWait is how long an answer may take before the question is counted lost, and
// stepSeconds how long a load that climbs holds each rate. A test has less of both.
var (
	answerWait  = time.Second
	stepSeconds = 2
)

const (
	// aSocket is how many questions a second leave from one.
	aSocket    = 2_000
	maxSockets = 64
	// firstRate is where a load that climbs begins.
	firstRate = 100
	// maxConnections bounds those a load of keys has open.
	maxConnections = 512
)

// loadTest is one under way.
type loadTest struct {
	Load
	at   netip.AddrPort
	nts  *ntsTest
	keys *agreement

	mu      sync.Mutex
	report  LoadReport
	seconds []*bucket
	kiss    string // the last one
	lasts   int    // how many seconds this rate is held
}

// bucket is a second whose answers are still coming.
type bucket struct {
	Second
	took []time.Duration
}

// Stress puts a load on a server of one's own. said is given the report each second, and
// one that is stopped ends with what it has. What is asked for past the bounds, or of a
// server that is somebody else's, is refused before anything is sent.
func Stress(ctx context.Context, l Load, said func(LoadReport)) (LoadReport, error) {
	if err := l.check(); err != nil {
		return LoadReport{}, err
	}
	usual := Port
	if l.What != LoadTime {
		usual = KEPort
	}
	at, _, err := resolve(ctx, l.Server, l.Port, usual)
	if err != nil {
		return LoadReport{}, err
	}
	own := ownNetworks()
	if !yours(at.Addr(), own) {
		return LoadReport{}, ErrNotYours
	}
	t := &loadTest{Load: l, at: at, report: LoadReport{Server: l.Server, Address: at.Addr().String(), Port: int(at.Port()), At: time.Now()}}
	if l.What != LoadTime {
		host, _ := splitHost(l.Server)
		t.nts = &ntsTest{NTSRequest: NTSRequest{CA: l.CA, Anyway: l.Anyway, Timeout: 3 * time.Second}, host: host, at: at}
		if t.nts.roots, err = certificate.Authorities(l.CA); err != nil {
			return LoadReport{}, err
		}
		if err := t.agree(ctx, own); err != nil {
			return LoadReport{}, err
		}
	}
	if l.Climb {
		t.climb(ctx, said)
	} else {
		t.hold(ctx, l.Rate, l.Seconds, said)
	}
	t.report.Done = ctx.Err() == nil
	t.report.Findings = t.report.judge(l.Climb)
	return t.report, nil
}

// agree has the keys a sealed load goes on with, and the server they are for, which is
// held to the same rule as the one that was named.
func (t *loadTest) agree(ctx context.Context, own []netip.Prefix) error {
	_, conn, err := t.nts.secure(ctx)
	if err != nil {
		return err
	}
	if t.keys, err = agree(ctx, conn, t.nts.Timeout, SIV256, SIV512); err != nil {
		return err
	}
	if t.What == LoadKeys {
		return nil
	}
	if len(t.keys.cookies) == 0 {
		return errors.New("the server gave no cookie")
	}
	to, err := t.nts.timeServer(ctx, t.keys)
	if err != nil {
		return err
	}
	if !yours(to.Addr(), own) {
		return ErrNotYours
	}
	t.at = to
	return nil
}

// climb doubles the rate while the server follows, then looks between the last one it
// did and the first it did not.
func (t *loadTest) climb(ctx context.Context, said func(LoadReport)) {
	follows := func(rate int) bool {
		n := len(t.report.Seconds)
		t.hold(ctx, rate, stepSeconds, said)
		sum := Second{}
		for _, s := range t.report.Seconds[n:] {
			sum.Sent += s.Sent
			sum.Answered += s.Answered
		}
		ok := sum.Sent > 0 && sum.follows()
		switch {
		case ctx.Err() != nil:
			return false
		case ok:
			t.report.Held = max(t.report.Held, rate)
		case t.report.Broke == 0 || rate < t.report.Broke:
			t.report.Broke = rate
		}
		return ok
	}
	for rate := min(firstRate, t.Rate); follows(rate) && rate < t.Rate; {
		rate = min(rate*2, t.Rate)
	}
	for range 3 {
		if ctx.Err() != nil || t.report.Broke == 0 || t.report.Broke-t.report.Held < 10 || t.report.Held == 0 {
			return
		}
		follows((t.report.Held + t.report.Broke) / 2)
	}
}

// hold sends at a rate for so many seconds, and waits for the last answers.
func (t *loadTest) hold(ctx context.Context, rate, seconds int, said func(LoadReport)) {
	first := len(t.report.Seconds)
	t.mu.Lock()
	t.seconds, t.lasts = nil, seconds
	for i := range seconds {
		t.seconds = append(t.seconds, &bucket{Second: Second{At: first + i, Rate: rate}})
	}
	t.mu.Unlock()
	run, stop := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer stop()
	start := time.Now()
	var senders sync.WaitGroup
	if t.What == LoadKeys {
		senders.Go(func() { t.keysFrom(run, ctx, start, rate) })
	} else {
		n := min(rate/aSocket+1, maxSockets)
		for i := range n {
			share := rate / n
			if i < rate%n {
				share++
			}
			senders.Go(func() { t.askFrom(run, start, share) })
		}
	}
	for i := range seconds {
		end := start.Add(time.Duration(i+1)*time.Second + answerWait)
		if !until(ctx, end) && time.Since(start) < time.Duration(i)*time.Second {
			break
		}
		t.close(i)
		if said != nil {
			t.report.Findings = t.report.judge(t.Climb)
			said(t.report)
		}
	}
	senders.Wait()
}

// until waits for a time, and says whether it came before the test was stopped.
func until(ctx context.Context, at time.Time) bool {
	timer := time.NewTimer(time.Until(at))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// close counts a second whose answers have all had their time.
func (t *loadTest) close(i int) {
	t.mu.Lock()
	b := t.seconds[i]
	t.seconds[i], t.report.Kiss = nil, t.kiss
	t.mu.Unlock()
	slices.Sort(b.took)
	if n := len(b.took); n > 0 {
		b.Half, b.Most95, b.Most99, b.Longest = b.took[n/2], b.took[n*95/100], b.took[n*99/100], b.took[n-1]
	}
	t.report.Seconds = append(t.report.Seconds, b.Second)
}

// count changes the second something was sent in, unless it is closed.
func (t *loadTest) count(second int, how func(b *bucket)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if second < len(t.seconds) && t.seconds[second] != nil {
		how(t.seconds[second])
	}
}

// came counts an answer.
func (t *loadTest) came(second int, took time.Duration, kiss string) {
	t.count(second, func(b *bucket) {
		switch {
		case kiss != "":
			b.Denied++
			t.kiss = kiss
		case took <= answerWait:
			b.Answered++
			b.took = append(b.took, took)
		}
	})
}

// paced calls send as many times as are due, each with the second it is in, until the
// time is over.
func (t *loadTest) paced(ctx context.Context, start time.Time, rate int, send func(second int, n int) bool) {
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	sent := 0
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			gone := now.Sub(start)
			if gone >= time.Duration(t.lasts)*time.Second {
				return
			}
			due := int(gone.Seconds()*float64(rate)) - sent
			// What this computer could not send is not made up for all at once, which would be
			// another load than the one asked for.
			if most := max(rate/50, 1); due > most {
				sent += due - most
				due = most
			}
			if due > 0 && !send(int(gone/time.Second), due) {
				return
			}
			sent += due
		}
	}
}

// asking is a question that was sent, and when.
type asking struct {
	at     time.Time
	second int
}

// askFrom asks the time from one socket.
func (t *loadTest) askFrom(ctx context.Context, start time.Time, rate int) {
	conn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(t.at))
	if err != nil {
		return
	}
	defer conn.Close()
	netaddr.HearRefusals(conn)
	_ = conn.SetReadBuffer(1 << 20)
	var mu sync.Mutex
	open := map[Timestamp]asking{}
	read := make(chan struct{})
	go func() {
		defer close(read)
		b := make([]byte, 2048)
		for {
			n, err := conn.Read(b)
			at := moment.Now()
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil {
				var timeout net.Error
				if errors.As(err, &timeout) && timeout.Timeout() {
					return
				}
				continue // the port refuses: what is sent next is lost as well
			}
			p, err := Read(b[:n])
			if err != nil {
				continue
			}
			mu.Lock()
			q, ok := open[p.Origin]
			delete(open, p.Origin)
			mu.Unlock()
			if !ok {
				continue
			}
			kiss := p.Kiss()
			if kiss == "" && p.Nak() {
				kiss = "NAK"
			}
			t.came(q.second, at.Sub(q.at), kiss)
		}
	}()
	t.paced(ctx, start, rate, func(second, n int) bool {
		sent := 0
		for range n {
			b, id := t.question()
			mu.Lock()
			open[id] = asking{moment.Now(), second}
			mu.Unlock()
			if _, err := conn.Write(b); err == nil || netaddr.Refused(err) {
				sent++
			}
		}
		t.count(second, func(b *bucket) { b.Sent += sent })
		mu.Lock()
		for id, q := range open {
			if len(open) > 4*rate+100 && time.Since(q.at) > answerWait {
				delete(open, id)
			}
		}
		mu.Unlock()
		return ctx.Err() == nil
	})
	_ = conn.SetReadDeadline(time.Now().Add(answerWait))
	<-read
}

// question is one, and the timestamp its answer will have.
func (t *loadTest) question() ([]byte, Timestamp) {
	p := Packet{Version: 4, Mode: ModeClient, Transmit: random()}
	if t.What == LoadSealed {
		var unique [32]byte
		var nonce [16]byte
		_, _ = rand.Read(unique[:])
		_, _ = rand.Read(nonce[:])
		// The same cookies again and again, which a client never does: they would show that
		// it is one client, and that is no secret here.
		cookie := t.keys.cookies[int(p.Transmit&7)%len(t.keys.cookies)]
		return protect(p, t.keys.ask, unique[:], cookie, 0, nonce[:]), p.Transmit
	}
	if t.Version != 0 {
		p.Version = uint8(t.Version)
	}
	if p.Version == 1 {
		p.Mode = ModeNone
	}
	b := p.Append(nil)
	if t.Key != nil {
		b = t.Key.Sign(b)
	}
	return b, p.Transmit
}

// keysFrom asks for keys, each on a connection of its own. all is the test's context: a
// connection begun is given the time to end.
func (t *loadTest) keysFrom(ctx, all context.Context, start time.Time, rate int) {
	room := make(chan struct{}, maxConnections)
	var under sync.WaitGroup
	t.paced(ctx, start, rate, func(second, n int) bool {
		for range n {
			select {
			case room <- struct{}{}:
			default:
				return true // as many as may be are open: the rate is not held
			}
			t.count(second, func(b *bucket) { b.Sent++ })
			under.Go(func() {
				defer func() { <-room }()
				begun := moment.Now()
				one, cancel := context.WithTimeout(all, answerWait)
				defer cancel()
				_, conn, err := t.nts.secure(one)
				if err == nil {
					_, err = agree(one, conn, time.Until(begun.Add(answerWait)), SIV256)
				}
				if err == nil {
					t.came(second, moment.Since(begun), "")
				}
			})
		}
		return true
	})
	under.Wait()
}

// ownNetworks are those this computer is on.
func ownNetworks() []netip.Prefix {
	list, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, a := range list {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out
}
