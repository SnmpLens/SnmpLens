//go:build !js

package network

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/idna"

	"SnmpLens/pkg/netaddr"
)

// dnsTypes is dnsTypeNames as they go on the wire.
var dnsTypes = map[string]dnsmessage.Type{
	"A": dnsmessage.TypeA, "AAAA": dnsmessage.TypeAAAA, "CNAME": dnsmessage.TypeCNAME, "MX": dnsmessage.TypeMX,
	"NS": dnsmessage.TypeNS, "TXT": dnsmessage.TypeTXT, "SOA": dnsmessage.TypeSOA, "SRV": dnsmessage.TypeSRV,
	"PTR": dnsmessage.TypePTR,
}

const (
	dnsPort        = 53
	defaultDNSWait = 2 * time.Second
	// dnsUDPSize is what EDNS says this side takes in one datagram: the size
	// that crosses any path unfragmented (DNS flag day 2020).
	dnsUDPSize = 1232
)

// dnsNames maps a name to what goes on the wire: accents to punycode, and the
// underscore of a service's name kept.
var dnsNames = idna.New(idna.MapForLookup(), idna.StrictDomainName(false), idna.Transitional(false))

// LookupDNS asks q's server, or the system's.
func LookupDNS(ctx context.Context, q DNSQuery) (DNSAnswer, error) {
	return lookupDNS(ctx, q, systemDNSServers)
}

func dnsQuestion(q DNSQuery) (dnsmessage.Question, string, error) {
	name := strings.TrimSpace(q.Name)
	if name == "" {
		return dnsmessage.Question{}, "", errors.New("there is no name to look up")
	}
	typeName := strings.ToUpper(strings.TrimSpace(q.Type))
	if a, err := netip.ParseAddr(netaddr.NormaliseTarget(name)); err == nil {
		name, typeName = reverseName(a), "PTR"
	}
	typ, ok := dnsTypes[typeName]
	if !ok {
		return dnsmessage.Question{}, "", fmt.Errorf("%q is not a record type SnmpLens asks for", q.Type)
	}
	if name != "." {
		ascii, err := dnsNames.ToASCII(name)
		if err != nil {
			return dnsmessage.Question{}, "", fmt.Errorf("%q is not a name: %w", q.Name, err)
		}
		name = strings.TrimSuffix(ascii, ".") + "."
	}
	for label := range strings.SplitSeq(strings.TrimSuffix(name, "."), ".") {
		if name != "." && (label == "" || len(label) > 63) {
			return dnsmessage.Question{}, "", fmt.Errorf("%q is not a name", q.Name)
		}
	}
	n, err := dnsmessage.NewName(name)
	if err != nil {
		return dnsmessage.Question{}, "", fmt.Errorf("%q is not a name: %w", q.Name, err)
	}
	return dnsmessage.Question{Name: n, Type: typ, Class: dnsmessage.ClassINET}, typeName, nil
}

// reverseName is the name an address's PTR is kept under.
func reverseName(a netip.Addr) string {
	a = a.Unmap()
	b := a.AsSlice()
	slices.Reverse(b)
	var s strings.Builder
	for _, o := range b {
		if a.Is4() {
			s.WriteString(strconv.Itoa(int(o)) + ".")
		} else {
			fmt.Fprintf(&s, "%x.%x.", o&0xf, o>>4)
		}
	}
	if a.Is4() {
		return s.String() + "in-addr.arpa."
	}
	return s.String() + "ip6.arpa."
}

// lookupDNS asks the servers in turn until one answers, each twice, since a
// datagram may be lost.
func lookupDNS(ctx context.Context, q DNSQuery, system func(context.Context) []string) (DNSAnswer, error) {
	question, typeName, err := dnsQuestion(q)
	if err != nil {
		return DNSAnswer{}, err
	}
	wait := q.Timeout
	if wait <= 0 {
		wait = defaultDNSWait
	}
	var servers []string
	if s := strings.TrimSpace(q.Server); s != "" {
		host, port := netaddr.SplitTarget(s, dnsPort)
		if err := netaddr.ValidTarget(host); err != nil {
			return DNSAnswer{}, err
		}
		servers = []string{net.JoinHostPort(host, strconv.Itoa(port))}
	} else if servers = system(ctx); len(servers) == 0 {
		return DNSAnswer{}, ErrNoDNSServer
	}
	var failed error
	for _, server := range servers {
		for range 2 {
			start := time.Now()
			ans, err := askDNS(ctx, server, question, wait)
			if err == nil {
				ans.Question, ans.Type, ans.Server, ans.Took = question.Name.String(), typeName, server, time.Since(start)
				return ans, nil
			}
			failed = fmt.Errorf("%s: %w", server, err)
			if ctx.Err() != nil {
				return DNSAnswer{}, ctx.Err()
			}
			if !isTimeout(err) {
				break
			}
		}
	}
	return DNSAnswer{}, failed
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout()
}

// askDNS asks one server: with EDNS, without it when the server does not know
// it, and over TCP when the answer was cut.
func askDNS(ctx context.Context, server string, question dnsmessage.Question, wait time.Duration) (DNSAnswer, error) {
	ans, err := exchangeDNS(ctx, "udp", server, question, true, wait)
	if err == nil && ans.Code == "FORMERR" {
		ans, err = exchangeDNS(ctx, "udp", server, question, false, wait)
	}
	if err != nil || !ans.Truncated {
		return ans, err
	}
	if whole, err := exchangeDNS(ctx, "tcp", server, question, true, wait); err == nil {
		whole.TCP = true
		return whole, nil
	}
	return ans, nil
}

func exchangeDNS(ctx context.Context, transport, server string, question dnsmessage.Question, edns bool, wait time.Duration) (DNSAnswer, error) {
	id := uint16(rand.Uint32())
	msg, err := packDNS(id, question, edns)
	if err != nil {
		return DNSAnswer{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	conn, err := new(net.Dialer).DialContext(ctx, transport, server)
	if err != nil {
		return DNSAnswer{}, err
	}
	defer conn.Close()
	// Closed when ctx ends, so a lookup given up is given up at once.
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)

	if transport == "tcp" {
		msg = append(binary.BigEndian.AppendUint16(nil, uint16(len(msg))), msg...)
	}
	if _, err := conn.Write(msg); err != nil {
		return DNSAnswer{}, orDone(ctx, err)
	}
	buf := make([]byte, 65535)
	for {
		n := 0
		if transport == "tcp" {
			if _, err = io.ReadFull(conn, buf[:2]); err == nil {
				n, err = io.ReadFull(conn, buf[:binary.BigEndian.Uint16(buf)])
			}
		} else {
			n, err = conn.Read(buf)
		}
		if err != nil {
			return DNSAnswer{}, orDone(ctx, err)
		}
		ans, ours, err := readDNS(buf[:n], id, question)
		if ours {
			return ans, err
		}
		// Not the answer to this question: a late one, or a forged one. The
		// next is waited for, until the deadline.
	}
}

// orDone is ctx's error when ctx is why the connection was closed.
func orDone(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func packDNS(id uint16, question dnsmessage.Question, edns bool) ([]byte, error) {
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: id, RecursionDesired: true})
	if err := b.StartQuestions(); err != nil {
		return nil, err
	}
	if err := b.Question(question); err != nil {
		return nil, err
	}
	if edns {
		if err := b.StartAdditionals(); err != nil {
			return nil, err
		}
		var h dnsmessage.ResourceHeader
		if err := h.SetEDNS0(dnsUDPSize, dnsmessage.RCodeSuccess, false); err != nil {
			return nil, err
		}
		if err := b.OPTResource(h, dnsmessage.OPTResource{}); err != nil {
			return nil, err
		}
	}
	return b.Finish()
}

// readDNS reads an answer; ours is false for a message that answers something
// else. A server that cannot read a question may leave it out of its answer.
func readDNS(msg []byte, id uint16, question dnsmessage.Question) (ans DNSAnswer, ours bool, err error) {
	var p dnsmessage.Parser
	h, err := p.Start(msg)
	if err != nil || h.ID != id || !h.Response {
		return ans, false, nil
	}
	asked, err := p.AllQuestions()
	if err != nil {
		return ans, false, nil
	}
	if len(asked) > 0 && (asked[0].Type != question.Type || !strings.EqualFold(asked[0].Name.String(), question.Name.String())) {
		return ans, false, nil
	}
	ans = DNSAnswer{Code: dnsCode(h.RCode), Authoritative: h.Authoritative, Truncated: h.Truncated}
	answers, err := p.AllAnswers()
	if err != nil {
		if h.Truncated {
			// Cut in the middle of a record: TCP is asked for the whole.
			return ans, true, nil
		}
		return ans, true, fmt.Errorf("the answer cannot be read: %w", err)
	}
	ans.Records = dnsRecords(answers)
	if authorities, err := p.AllAuthorities(); err == nil {
		ans.Authority = dnsRecords(authorities)
	}
	return ans, true, nil
}

func dnsCode(c dnsmessage.RCode) string {
	names := []string{"NOERROR", "FORMERR", "SERVFAIL", "NXDOMAIN", "NOTIMP", "REFUSED"}
	if int(c) < len(names) {
		return names[c]
	}
	return "RCODE" + strconv.Itoa(int(c))
}

func dnsRecords(rs []dnsmessage.Resource) []DNSRecord {
	out := make([]DNSRecord, 0, len(rs))
	for _, r := range rs {
		typ := strings.TrimPrefix(r.Header.Type.String(), "Type")
		if _, err := strconv.Atoi(typ); err == nil {
			typ = "TYPE" + typ
		}
		out = append(out, DNSRecord{Name: printable(r.Header.Name.String()), Type: typ, TTL: r.Header.TTL, Value: printable(dnsValue(r.Body))})
	}
	return out
}

func dnsValue(b dnsmessage.ResourceBody) string {
	switch r := b.(type) {
	case *dnsmessage.AResource:
		return netip.AddrFrom4(r.A).String()
	case *dnsmessage.AAAAResource:
		return netip.AddrFrom16(r.AAAA).String()
	case *dnsmessage.CNAMEResource:
		return r.CNAME.String()
	case *dnsmessage.NSResource:
		return r.NS.String()
	case *dnsmessage.PTRResource:
		return r.PTR.String()
	case *dnsmessage.MXResource:
		return fmt.Sprintf("%d %s", r.Pref, r.MX.String())
	case *dnsmessage.SRVResource:
		return fmt.Sprintf("%d %d %d %s", r.Priority, r.Weight, r.Port, r.Target.String())
	case *dnsmessage.SOAResource:
		return fmt.Sprintf("%s %s %d %d %d %d %d", r.NS.String(), r.MBox.String(), r.Serial, r.Refresh, r.Retry, r.Expire, r.MinTTL)
	case *dnsmessage.TXTResource:
		// One text, cut in strings of 255 octets on the wire only.
		return strings.Join(r.TXT, "")
	case *dnsmessage.UnknownResource:
		// RFC 3597's way of writing what a program does not know.
		return fmt.Sprintf(`\# %d %s`, len(r.Data), hex.EncodeToString(r.Data))
	}
	return ""
}

// printable writes what a server sent so that it stays on its line: a record
// is whatever its zone's owner put in it.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar || unicode.Is(unicode.Bidi_Control, r) {
			return '�'
		}
		return r
	}, s)
}

var errServersOnly = errors.New("only the servers' addresses were wanted")

// systemDNSServers is the system's DNS servers as Go reads them — resolv.conf,
// or Windows' adapters — found by letting its resolver dial them: it is handed
// each address, and nothing is sent.
func systemDNSServers(ctx context.Context) []string {
	var (
		mu      sync.Mutex
		servers []string
	)
	r := &net.Resolver{PreferGo: true, Dial: func(_ context.Context, _, address string) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		if !slices.Contains(servers, address) {
			servers = append(servers, address)
		}
		return nil, errServersOnly
	}}
	_, _ = r.LookupNS(ctx, "snmplens.invalid.")
	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(servers)
}
