//go:build !js

package dnscheck

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"slices"
	"strings"
	"sync"

	"github.com/miekg/dns"

	"SnmpLens/pkg/moment"
)

// foreign is a name nobody's server holds but IANA's, kept for examples (RFC 2606): one that
// finds it asked somebody for it.
const foreign = "example.com."

// examine looks at the servers themselves, those that were typed or else the one that
// answered: four questions each at most, and a zone when one is given.
func (c *check) examine(ctx context.Context) {
	servers := as(Typed, c.servers...)
	if len(servers) == 0 {
		for _, s := range as(System, c.mine...) {
			if len(servers) == 0 && slices.ContainsFunc(c.report.Answers, func(a Answer) bool { return a.Server == s.label && a.Code != "" }) {
				servers = append(servers, s)
			}
		}
	}
	// A page is asked in one way only, and says nothing of the server behind it.
	servers = slices.DeleteFunc(servers, func(s asked) bool { return s.Over == OverHTTPS })
	exams := make([]*Exam, min(len(servers), maxExamined))
	var working sync.WaitGroup
	for i, s := range servers[:len(exams)] {
		working.Go(func() { exams[i] = c.exam(ctx, s) })
	}
	working.Wait()
	if ctx.Err() != nil {
		return
	}
	for _, e := range exams {
		c.report.Exams = append(c.report.Exams, *e)
	}
	c.say()
}

func (c *check) exam(ctx context.Context, s asked) *Exam {
	e := &Exam{Server: s.label}
	if i := slices.IndexFunc(c.report.Answers, func(a Answer) bool { return a.Server == s.label }); i >= 0 && c.report.Answers[i].Code == "" {
		e.Why = c.report.Answers[i].Why // it would be waited for again
		return e
	}
	l := c.open(ctx, s.Server)
	defer l.close()
	if !l.at.IsValid() {
		e.Why = l.last.why
		return e
	}
	e.Address, e.Public = l.at.String(), Public(l.at.Addr())
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	cookie := hex.EncodeToString(b)
	q := asking{name: c.name, typ: dns.StringToType[c.report.Types[0]], cookie: cookie}
	r := l.ask(ctx, q)
	if r.msg == nil {
		e.Why = r.why
		return e
	}
	e.Code = r.code()
	if o := r.msg.IsEdns0(); o != nil {
		e.EDNS, e.Size = true, int(o.UDPSize())
		for _, opt := range o.Option {
			if k, ok := opt.(*dns.EDNS0_COOKIE); ok && len(k.Cookie) > len(cookie) && strings.HasPrefix(k.Cookie, cookie) {
				e.Cookies = true
			}
		}
	}
	if s.Over != OverTLS {
		t := c.exchange(ctx, OverTCP, l.at, q.message())
		if e.TCP, e.TCPTook = Yes, t.took; t.msg == nil {
			e.TCP, e.TCPWhy, e.TCPTook = No, t.why, 0
		}
	}
	if r = l.ask(ctx, asking{name: foreign, typ: dns.TypeA}); r.msg != nil && !r.msg.Authoritative {
		// It found the name, or says that nobody has it: on a network with a root of its own.
		found := len(r.msg.Answer) > 0 || r.msg.Rcode == dns.RcodeNameError
		if e.Resolves = No; found && r.msg.RecursionAvailable {
			e.Resolves = Yes
		} else if r.msg.RecursionAvailable && r.msg.Rcode == dns.RcodeServerFailure {
			e.Resolves = "" // it would, and could not
		}
	}
	if c.Zone != "" && ctx.Err() == nil {
		c.transfer(ctx, l, e)
	}
	return e
}

// transfer asks for a whole zone, and counts what comes until its end or until that is
// enough to know. None of it is kept.
func (c *check) transfer(ctx context.Context, l *line, e *Exam) {
	e.Zone = c.Zone
	ctx, cancel := context.WithTimeout(ctx, transferWait)
	defer cancel()
	start := moment.Now()
	var conn net.Conn
	over := OverTCP
	if l.to.Over == OverTLS {
		over = OverTLS
		if conn = l.dial(ctx, "dot"); conn == nil {
			return
		}
	} else {
		var err error
		if conn, err = new(net.Dialer).DialContext(ctx, "tcp", l.at.String()); err != nil {
			return
		}
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	m := &dns.Msg{MsgHdr: dns.MsgHdr{Id: dns.Id()}, Question: []dns.Question{{Name: c.Zone, Qtype: dns.TypeAXFR, Qclass: dns.ClassINET}}}
	if c.send(conn, over, m) != nil {
		return
	}
	marks := 0 // its SOA is the first record and the last
	for marks < 2 {
		b, err := receive(conn, over)
		var got *dns.Msg
		if err == nil {
			if got, err = read(b, m); got == nil && err == nil {
				continue
			}
		}
		if err != nil || got.Rcode != dns.RcodeSuccess || len(got.Answer) == 0 {
			break
		}
		for _, rr := range got.Answer {
			if soa := rr.Header().Rrtype == dns.TypeSOA; soa {
				if marks++; marks == 2 {
					break
				}
			} else if marks == 0 {
				return // that is no zone
			}
			e.Records++
		}
		if e.Records >= MaxTransfer {
			break
		}
	}
	e.Took = moment.Since(start)
	if e.Transfer = No; e.Records > 1 {
		e.Transfer, e.More = Yes, marks < 2
	}
}
