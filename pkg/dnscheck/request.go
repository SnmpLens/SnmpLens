// Package dnscheck asks DNS servers a question, and looks into the answer: what several
// servers say beside each other, the way down from the root, the chain of keys of DNSSEC
// checked here, and what a server does that it should not.
//
// The questions are its own and not the system's resolver's, which gives the values alone:
// neither who answered, nor for how long the answer holds, nor why there is none.
package dnscheck

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"SnmpLens/pkg/netaddr"
)

// AllTypes asks for each of the usual types.
const AllTypes = "ALL"

var types = []string{"A", "AAAA", "CNAME", "MX", "NS", "TXT", "SOA", "SRV", "PTR", "CAA", "HTTPS", "SVCB", "DS", "DNSKEY", "TLSA", "SSHFP", "NAPTR"}

// Types names the types that can be asked for, in the order a window offers them.
func Types() []string { return slices.Clone(types) }

// Request is what is asked.
type Request struct {
	// Name is asked as it is typed, with no search domain added. An address is asked as the
	// name it has, whatever the type.
	Name string `json:"name"`
	Type string `json:"type"`
	// Servers are those to ask, as ParseServer reads them; the system's when there is none.
	Servers []string `json:"servers,omitempty"`
	// Compare asks the system's servers and the zone's own as well, Walk goes down from the
	// root, Secure checks DNSSEC, and Examine looks at the servers themselves.
	Compare bool `json:"compare,omitempty"`
	Walk    bool `json:"walk,omitempty"`
	Secure  bool `json:"secure,omitempty"`
	Examine bool `json:"examine,omitempty"`
	// Zone is asked for whole of the servers that are examined: nothing else tries that.
	Zone string `json:"zone,omitempty"`
	// Timeout is how long an answer is waited for, 2 s when it is zero.
	Timeout time.Duration `json:"timeout,omitempty"`
}

// How a server is asked.
const (
	OverUDP   = "udp"
	OverTCP   = "tcp"
	OverTLS   = "tls"
	OverHTTPS = "https"
)

// Server is one to ask.
type Server struct {
	Over string
	Host string
	Port int
	Path string // of HTTPS
}

func (s Server) String() string {
	at := s.Host
	if usual := map[string]int{OverTLS: 853, OverHTTPS: 443}[s.Over]; s.Port != max(usual, 53) {
		at = net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	} else if s.Over != OverUDP && strings.Contains(s.Host, ":") {
		at = "[" + s.Host + "]"
	}
	if s.Over == OverUDP {
		return at
	}
	return s.Over + "://" + at + s.Path
}

// ParseServer reads a server as a person writes it: an address or a name, with a port when it
// is not the usual one, tcp:// or tls:// before it, or the address of a page for DNS over
// HTTPS, whose path is /dns-query when none is given.
func ParseServer(text string) (Server, error) {
	text = strings.TrimSpace(text)
	// A page may be pasted with a password in it, which an error does not repeat: a server
	// writes it down.
	if strings.Contains(text, "@") {
		return Server{}, errors.New("a DNS server has no user and no password")
	}
	if strings.ContainsFunc(text, unicode.IsSpace) {
		return Server{}, fmt.Errorf("%q is not a DNS server", text)
	}
	over, rest, named := strings.Cut(text, "://")
	if !named {
		over, rest = OverUDP, text
	}
	s := Server{Over: strings.ToLower(over), Port: 53}
	switch s.Over {
	case OverUDP, OverTCP:
	case OverTLS:
		s.Port = 853
	case OverHTTPS:
		// Providers write theirs as a template (RFC 8484, 4.1).
		text, _, _ = strings.Cut(text, "{")
		u, err := url.Parse(text)
		if err != nil || u.Fragment != "" {
			return Server{}, fmt.Errorf("%q is not the address of a DNS server", text)
		}
		s.Port = 443
		rest, s.Path = u.Host, u.EscapedPath()
		if s.Path == "" || s.Path == "/" {
			s.Path = "/dns-query"
		}
		if u.RawQuery != "" {
			s.Path += "?" + u.RawQuery
		}
	default:
		return Server{}, fmt.Errorf("a DNS server is not asked over %q: write tls:// or https://, or its address alone", over)
	}
	s.Host, s.Port = netaddr.SplitTarget(strings.TrimSuffix(rest, "/"), s.Port)
	if err := netaddr.ValidTarget(s.Host); err != nil {
		return Server{}, err
	}
	return s, nil
}

// SplitServers cuts what a person typed into servers.
func SplitServers(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(", ;\t\r\n", r) })
}

var (
	// ErrNoServer is a system with no DNS server set.
	ErrNoServer = errors.New("this system has no DNS server set")
	// ErrBrowser is what the browser demo answers: a page sends no datagram.
	ErrBrowser = errors.New("a DNS lookup goes out on the network of the computer it runs on, which a web page has no access to: download SnmpLens to look names up")
)
