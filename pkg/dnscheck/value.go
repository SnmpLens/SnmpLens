//go:build !js

package dnscheck

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/miekg/dns"
	"golang.org/x/net/idna"

	"SnmpLens/pkg/netaddr"
)

// names maps a name to what goes on the wire: accents to punycode, and the underscore of a
// service's name kept.
var names = idna.New(idna.MapForLookup(), idna.StrictDomainName(false), idna.Transitional(false))

// wire is a name as it is asked.
func wire(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("there is no name to look up")
	}
	if name == "." {
		return name, nil
	}
	ascii, err := names.ToASCII(name)
	if err != nil {
		return "", fmt.Errorf("%q is not a name: %w", name, err)
	}
	ascii = strings.TrimSuffix(ascii, ".") + "."
	if _, ok := dns.IsDomainName(ascii); !ok || ascii == "." || strings.Contains(ascii, " ") {
		return "", fmt.Errorf("%q is not a name", name)
	}
	return ascii, nil
}

// question is the name and the types of a request, as they are asked.
func (q *Request) question() (string, []string, error) {
	if a, err := netip.ParseAddr(netaddr.NormaliseTarget(q.Name)); err == nil {
		name, err := dns.ReverseAddr(a.Unmap().WithZone("").String())
		return name, []string{"PTR"}, err
	}
	name, err := wire(q.Name)
	if err != nil {
		return "", nil, err
	}
	typ := strings.ToUpper(strings.TrimSpace(q.Type))
	if typ == AllTypes {
		return name, slices.Clone(usual), nil
	}
	if !slices.Contains(types, typ) {
		return "", nil, fmt.Errorf("%q is not a record type SnmpLens asks for", q.Type)
	}
	return name, []string{typ}, nil
}

// readable is how a name in punycode reads, empty when it has none.
func readable(name string) string {
	if !strings.Contains(strings.ToLower(name), "xn--") {
		return ""
	}
	u, err := idna.Display.ToUnicode(strings.TrimSuffix(name, "."))
	if err != nil || u == strings.TrimSuffix(name, ".") {
		return ""
	}
	return printable(u)
}

// The most of an answer that is shown: a zone may have thousands of records under a name.
const (
	maxRecords = 500
	maxValue   = 4096
)

func records(rrs []dns.RR) []Record {
	var out []Record
	for _, rr := range rrs[:min(len(rrs), maxRecords)] {
		h := rr.Header()
		if h.Rrtype == dns.TypeOPT {
			continue
		}
		r := Record{Name: h.Name, Type: typeName(h.Rrtype), TTL: h.Ttl, Value: value(rr)}
		if t := target(rr); t != "" {
			r.Unicode = readable(t)
		}
		out = append(out, r)
	}
	return out
}

func typeName(t uint16) string {
	if n, ok := dns.TypeToString[t]; ok {
		return n
	}
	return fmt.Sprintf("TYPE%d", t)
}

// target is the name a record leads to.
func target(rr dns.RR) string {
	switch r := rr.(type) {
	case *dns.CNAME:
		return r.Target
	case *dns.DNAME:
		return r.Target
	case *dns.NS:
		return r.Ns
	case *dns.PTR:
		return r.Ptr
	case *dns.MX:
		return r.Mx
	case *dns.SRV:
		return r.Target
	case *dns.HTTPS:
		return r.Target
	case *dns.SVCB:
		return r.Target
	}
	return ""
}

// value writes what a record holds, in the way of a zone's file but for a text, which is
// read: one text, cut in strings of 255 octets on the wire only.
func value(rr dns.RR) string {
	s := ""
	switch r := rr.(type) {
	case *dns.TXT:
		s = printable(text(r.Txt))
	case *dns.DNSKEY:
		s = fmt.Sprintf("%s (%d)", body(rr), r.KeyTag())
	default:
		s = body(rr)
	}
	if len(s) > maxValue {
		cut := maxValue
		for !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}

// body is a record without its name, its type and how long it holds.
func body(rr dns.RR) string {
	if u, ok := rr.(*dns.RFC3597); ok {
		return fmt.Sprintf(`\# %d %s`, len(u.Rdata)/2, u.Rdata)
	}
	return printable(strings.TrimPrefix(rr.String(), rr.Header().String()))
}

// text undoes the way octets are written in a zone's file.
func text(parts []string) string {
	var b strings.Builder
	for _, s := range parts {
		for i := 0; i < len(s); i++ {
			switch {
			case s[i] != '\\' || i+1 == len(s):
				b.WriteByte(s[i])
			case i+3 < len(s) && digits(s[i+1:i+4]):
				b.WriteByte((s[i+1]-'0')*100 + (s[i+2]-'0')*10 + s[i+3] - '0')
				i += 3
			default:
				i++
				b.WriteByte(s[i])
			}
		}
	}
	return b.String()
}

func digits(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}

// printable writes what a server sent so that it stays on its line: a record is whatever its
// zone's owner put in it.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return '�'
		}
		return r
	}, s)
}

// says is what an answer says of a name and a type, to be compared.
func says(m *dns.Msg, name string, typ uint16) saying {
	s := saying{code: code(m.Rcode)}
	for _, rr := range m.Answer {
		switch h := rr.Header(); {
		case h.Rrtype == typ && (target(rr) != "" || typ == dns.TypeSOA):
			s.values = append(s.values, strings.ToLower(value(rr))) // names, whose case is nothing
		case h.Rrtype == typ:
			s.values = append(s.values, value(rr))
		case h.Rrtype == dns.TypeCNAME && strings.EqualFold(h.Name, name):
			s.alias = strings.ToLower(rr.(*dns.CNAME).Target)
		}
	}
	slices.Sort(s.values)
	s.values = slices.Compact(s.values)
	return s
}
