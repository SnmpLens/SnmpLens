package ntp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"time"

	"SnmpLens/pkg/netaddr"
)

// Request is what to ask a server.
type Request struct {
	Server string `json:"server"`
	Port   int    `json:"port,omitempty"` // 123 when it is 0
	// Readings is how many times the time is asked, and Every what passes between two
	// questions, whatever they are.
	Readings int           `json:"readings"`
	Every    time.Duration `json:"every,omitempty"`
	Timeout  time.Duration `json:"timeout,omitempty"`
	Key      *Key          `json:"key,omitempty"`
	// Quick asks in version 4 alone, and nothing but the time.
	Quick bool `json:"quick,omitempty"`
	// Strangers asks for what a server should tell nobody it does not know, and Chain for
	// the servers it has its time from, up to the source.
	Strangers bool `json:"strangers,omitempty"`
	Chain     bool `json:"chain,omitempty"`
}

// The bounds of a request.
const (
	MaxReadings = 100
	minEvery    = 100 * time.Millisecond
	maxEvery    = 64 * time.Second
	maxTimeout  = 10 * time.Second
	maxChain    = 8
)

// Often is how long to leave between two questions when nothing is said: two seconds is
// what a server that limits its clients allows, and one at home seldom does.
func Often(a netip.Addr) time.Duration {
	if a = a.Unmap(); a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return 250 * time.Millisecond
	}
	return 2 * time.Second
}

// patience is what a server that limits its clients wants between two questions, and four
// times that over a longer while: ntpd's own defaults. A test has less of it.
var patience = 2 * time.Second

// analysis is one under way.
type analysis struct {
	Request
	at     netip.AddrPort
	report Report
	said   func(Report)
	asked  time.Time // when the last question left
	heard  bool      // whether it ever answered
}

// ErrBrowser is what the browser demo answers of a server that is not in the page: Listen's
// own is, on the network Go makes up there, and is asked as any other.
var ErrBrowser = errors.New("a time server is asked over the network of the computer it runs on, which a web page has no access to: download SnmpLens to ask yours, or ask 127.0.0.1 while the Listen page answers")

// splitHost is a server and the port it names, 0 when it names none.
func splitHost(server string) (host string, port int) { return netaddr.SplitTarget(server, 0) }

// resolve finds the address to ask, and all those the name has.
func resolve(ctx context.Context, server string, port, usual int) (netip.AddrPort, []string, error) {
	if port == 0 {
		port = usual
	}
	host, named := splitHost(server)
	if named != 0 {
		port = named
	}
	if err := netaddr.ValidTarget(host); err != nil {
		return netip.AddrPort{}, nil, err
	}
	if port < 1 || port > 65535 {
		return netip.AddrPort{}, nil, fmt.Errorf("%d is not a port", port)
	}
	if a, err := netip.ParseAddr(host); runtime.GOOS == "js" && (err != nil || !a.IsLoopback()) {
		return netip.AddrPort{}, nil, ErrBrowser
	}
	found, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return netip.AddrPort{}, nil, err
	}
	if len(found) == 0 {
		return netip.AddrPort{}, nil, fmt.Errorf("%s has no address", host)
	}
	var all []string
	for _, a := range found {
		if s := a.Unmap().String(); !slices.Contains(all, s) {
			all = append(all, s)
		}
	}
	return netip.AddrPortFrom(found[0].Unmap(), uint16(port)), all, nil
}

// Analyse asks a server everything the request names. said is given the report each time
// there is more in it. One that is stopped ends with what it has and no error.
func Analyse(ctx context.Context, q Request, said func(Report)) (Report, error) {
	if q.Key != nil {
		if err := q.Key.check(); err != nil {
			return Report{}, err
		}
	}
	at, all, err := resolve(ctx, q.Server, q.Port, Port)
	if err != nil {
		return Report{}, err
	}
	if q.Every == 0 {
		q.Every = Often(at.Addr())
	}
	if q.Timeout == 0 {
		q.Timeout = 2 * time.Second
	}
	q.Every, q.Timeout = min(max(q.Every, minEvery), maxEvery), min(max(q.Timeout, minEvery), maxTimeout)
	q.Readings = min(max(q.Readings, 1), MaxReadings)
	a := &analysis{Request: q, at: at, said: said,
		report: Report{Server: q.Server, Address: at.Addr().String(), Addresses: all, Port: int(at.Port()), At: time.Now()}}
	a.run(ctx)
	a.report.Done = ctx.Err() == nil
	a.say()
	return a.report, nil
}

func (a *analysis) say() {
	a.report.Findings = a.report.judge(ownAddresses())
	if a.said != nil {
		a.said(a.report)
	}
}

func (a *analysis) run(ctx context.Context) {
	newest := 0
	for v := 4; v >= 1 && ctx.Err() == nil; v-- {
		e, _ := a.ask(ctx, a.at, question{version: uint8(v)})
		if ctx.Err() != nil {
			return
		}
		a.report.Versions = append(a.report.Versions, e)
		if e.Good() && newest == 0 {
			newest = v
		}
		a.say()
		if a.Quick {
			break
		}
	}
	if newest == 0 && a.Quick {
		return
	}
	if newest == 0 {
		// Nothing listens there, or it answers those alone who have a key.
		newest = 4
		if a.report.Versions[0].Why != Silent {
			return
		}
	}
	for range a.Readings {
		if !a.heard {
			break
		}
		e, _ := a.ask(ctx, a.at, question{version: uint8(newest)})
		if ctx.Err() != nil {
			return
		}
		a.report.Readings = append(a.report.Readings, e)
		a.say()
	}
	best := a.report.Best()
	if a.Quick {
		return
	}
	if best != nil && newest == 4 {
		// Asked again with the server's own receive time as the origin, one that knows the
		// interleaved mode (RFC 9769) answers with the time its last answer really left. It
		// keeps those of a client that has shown it wants them, so not before the third.
		e, back := a.ask(ctx, a.at, question{version: 4})
		for i := 0; i < 2 && e.Answer != nil && e.Answer.Receive != 0 && !back.interleaved; i++ {
			e, back = a.ask(ctx, a.at, question{version: 4, origin: e.Answer.Receive})
		}
		a.report.Interleaved = back.interleaved
	}
	if a.Key != nil && ctx.Err() == nil {
		a.keyed(ctx, uint8(newest))
		a.say()
	}
	if a.Strangers && ctx.Err() == nil {
		a.strangers(ctx)
		a.say()
	}
	if a.Chain && best != nil {
		a.chain(ctx, best)
	}
}

// keyed asks with the key, then with another under the same number.
func (a *analysis) keyed(ctx context.Context, version uint8) {
	k := Keyed{ID: a.Key.ID, Kind: a.Key.Kind}
	e, back := a.ask(ctx, a.at, question{version: version, key: a.Key})
	k.With = e
	if e.Answer != nil {
		k.Nak, k.Signed = e.Answer.Nak(), a.Key.Signed(back.raw, e.Answer)
	}
	if k.Signed && ctx.Err() == nil {
		other := &Key{ID: a.Key.ID, Kind: a.Key.Kind, Octets: make([]byte, len(a.Key.Octets))}
		_, _ = rand.Read(other.Octets)
		if !bytes.Equal(other.Octets, a.Key.Octets) {
			w, back := a.ask(ctx, a.at, question{version: version, key: other})
			k.Tried = true
			k.Fooled = w.Good() && (other.Signed(back.raw, w.Answer) || a.Key.Signed(back.raw, w.Answer))
		}
	}
	if ctx.Err() == nil {
		a.report.Key = &k
	}
}

// chain follows a server to the one it has its time from, and so on to the source. An
// address that answers nothing ends it, as one that was already seen.
func (a *analysis) chain(ctx context.Context, best *Exchange) {
	seen := map[netip.Addr]bool{a.at.Addr(): true}
	for last := best; last.Good() && len(a.report.Chain) < maxChain; {
		_, next := last.Answer.Source()
		if !next.IsValid() || last.Answer.Itself() || !next.IsGlobalUnicast() || seen[next] {
			return
		}
		seen[next] = true
		e, _ := a.ask(ctx, netip.AddrPortFrom(next, Port), question{version: 4})
		if ctx.Err() != nil {
			return
		}
		a.report.Chain = append(a.report.Chain, Hop{Address: next.String(), Reading: e})
		a.say()
		last = &a.report.Chain[len(a.report.Chain)-1].Reading
	}
}

// question is a time asked for.
type question struct {
	version uint8
	key     *Key
	// origin is the server's own time of an answer before, for the interleaved mode.
	origin Timestamp
}

func random() Timestamp {
	var b [8]byte
	_, _ = rand.Read(b[:])
	b[0] |= 1 // never zero, which is no time
	return Timestamp(binary.BigEndian.Uint64(b[:]))
}
