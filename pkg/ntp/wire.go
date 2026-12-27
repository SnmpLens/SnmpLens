package ntp

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"syscall"
	"time"

	"SnmpLens/pkg/netaddr"
)

// answer is what the report does not keep of one.
type answer struct {
	raw []byte
	// interleaved says that it was given in the interleaved mode.
	interleaved bool
}

// wait holds the next question back until Every has passed since the last one.
func (a *analysis) wait(ctx context.Context) bool {
	left := time.Until(a.asked.Add(a.Every))
	if a.asked.IsZero() || left <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(left)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// ask sends one question, and once more when nothing came: a datagram may be lost, and a
// server that limits its clients drops what comes too fast. One that had answered is then
// asked less often from there on, which the report says.
func (a *analysis) ask(ctx context.Context, to netip.AddrPort, q question) (Exchange, answer) {
	e, back := a.once(ctx, to, q)
	hurried := e.Answer != nil && e.Answer.Kiss() == "RATE"
	if to != a.at || !hurried && (e.Why != Silent || q.key != nil && !a.report.Hurried) {
		a.heard = a.heard || e.Answer != nil
		return e, back
	}
	every := a.Every
	a.Every = max(every, patience)
	if a.report.Hurried {
		a.Every = max(every, 4*patience)
	}
	again, backAgain := a.once(ctx, to, q)
	if ctx.Err() != nil {
		return e, back
	}
	if again.Answer != nil && again.Answer.Kiss() != "RATE" && (a.heard || hurried) {
		a.report.Hurried = a.Every > every || a.report.Hurried
	} else if !hurried {
		a.Every = every // it is not a matter of haste
	}
	a.heard = a.heard || again.Answer != nil
	return again, backAgain
}

// once sends one question and waits for its answer, from a port of its own as RFC 9109
// asks: a port that never moves is one a stranger can answer to.
func (a *analysis) once(ctx context.Context, to netip.AddrPort, q question) (Exchange, answer) {
	if !a.wait(ctx) {
		return Exchange{Version: int(q.version)}, answer{}
	}
	p := Packet{Version: q.version, Mode: ModeClient, Transmit: random(), Origin: q.origin}
	if q.version == 1 {
		p.Mode = ModeNone
	}
	if q.origin != 0 {
		p.Receive = random()
	}
	b := p.Append(nil)
	if q.key != nil {
		b = q.key.Sign(b)
	}
	e, back := exchange(ctx, to, b, &p, a.Timeout)
	a.asked = time.Now()
	return e, back
}

// exchange sends b, which is p, and reads until p is answered. An answer to something
// else is kept only when nothing better came.
func exchange(ctx context.Context, to netip.AddrPort, b []byte, p *Packet, timeout time.Duration) (Exchange, answer) {
	e := Exchange{Version: int(p.Version), Asked: len(b)}
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", to.String())
	if err != nil {
		e.Why = Unreachable
		return e, answer{}
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	var back answer
	// Taken last, and what follows counted from it by the clock that never goes back.
	e.Sent = time.Now()
	if _, err := conn.Write(b); err != nil {
		e.Why = whyNot(err)
		return e, back
	}
	buf := make([]byte, 65535)
	for {
		n, err := conn.Read(buf)
		took := time.Since(e.Sent)
		if err != nil {
			if e.Why == "" {
				e.Why = whyNot(err)
			}
			return e, back
		}
		got, err := Read(buf[:n])
		why := ""
		switch {
		case err != nil:
			why = WrongRead
		case p.Origin != 0 && got.Origin == p.Receive:
			back.interleaved = true
		case got.Origin != p.Transmit:
			why = WrongOrigin
		case got.Mode != ModeServer && (p.Version != 1 || got.Mode != ModeNone):
			why = WrongMode
		}
		if why != "" && e.Answer != nil {
			continue
		}
		e.Answer, e.Why, e.Octets = &got, why, n
		back.raw = append([]byte(nil), buf[:n]...)
		if len(got.MAC) > 0 {
			got.MAC = back.raw[n-len(got.MAC):]
		}
		got.Extensions = nil
		if why != "" {
			continue
		}
		if got.Kiss() == "" && !back.interleaved {
			e.measure(took)
		}
		return e, back
	}
}

// measure works out the offset and the delay of an answer that took this long.
func (e *Exchange) measure(took time.Duration) {
	in, out := e.Answer.Receive.Time(e.Sent), e.Answer.Transmit.Time(e.Sent)
	held := out.Sub(in)
	if in.IsZero() || out.IsZero() || held < 0 {
		e.Why = WrongOrder
		return
	}
	e.Delay = max(took-held, 0)
	e.Offset = in.Sub(e.Sent)/2 + out.Sub(e.Sent.Add(took))/2
}

// wsaConnReset is what Windows says of a datagram that was refused.
const wsaConnReset = syscall.Errno(10054)

// whyNot is an error of a socket as the report says it.
func whyNot(err error) string {
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded), errors.Is(err, net.ErrClosed):
		return Silent
	case netaddr.Refused(err), errors.Is(err, wsaConnReset):
		return Refused
	}
	return Unreachable
}

// strangers asks what a server should tell nobody it does not know.
func (a *analysis) strangers(ctx context.Context) {
	t := Told{}
	ask := func(op byte, association uint16) ([]byte, int, int) {
		if !a.wait(ctx) {
			return nil, 0, 0
		}
		c := control{op: op, sequence: uint16(random())}
		q := controlQuestion(op, c.sequence, association)
		came := a.gather(ctx, q, c.add)
		if c.refused != 0 {
			came = 0
		}
		return c.data(), len(q), came
	}
	vars, asked, octets := ask(opVariables, 0)
	t.Vars, t.Asked, t.Octets = variables(string(vars)), asked, octets
	if octets > 0 {
		list, _, _ := ask(opStatus, 0)
		for _, p := range associations(list) {
			if ctx.Err() != nil {
				return
			}
			vars, _, _ := ask(opVariables, p.ID)
			p.Vars = variables(string(vars))
			t.Peers = append(t.Peers, p)
			told := t
			a.report.Told = &told
			a.say()
		}
	}
	if !a.wait(ctx) {
		return
	}
	t.ListAsked = len(listQuestion)
	listed := false
	came := a.gather(ctx, listQuestion, func(b []byte) bool { listed = listed || isList(b); return !listed })
	if listed {
		t.Listed = came
	}
	if ctx.Err() == nil {
		a.report.Told = &t
	}
}

// gather sends b and counts the octets that come back, until enough says that it has
// what it wants, or a second went by with nothing. A server that goes on for ever is left
// after five.
func (a *analysis) gather(ctx context.Context, b []byte, enough func([]byte) bool) (octets int) {
	defer func() { a.asked = time.Now() }()
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", a.at.String())
	if err != nil {
		return 0
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	if _, err := conn.Write(b); err != nil {
		return 0
	}
	buf := make([]byte, 65535)
	pause := min(a.Timeout, time.Second)
	over := time.Now().Add(5 * pause)
	for parts := 0; parts < 256 && time.Now().Before(over); parts++ {
		_ = conn.SetReadDeadline(time.Now().Add(pause))
		n, err := conn.Read(buf)
		if err != nil {
			return octets
		}
		octets += n
		if enough(append([]byte(nil), buf[:n]...)) {
			return octets
		}
	}
	return octets
}

// ownAddresses are this computer's.
func ownAddresses() []netip.Addr {
	list, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range list {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Addr().Unmap())
		}
	}
	return out
}
