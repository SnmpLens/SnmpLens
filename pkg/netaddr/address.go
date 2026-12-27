package netaddr

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// NormaliseTarget puts an address into the form gosnmp expects.
//
// gosnmp builds its dial string with net.JoinHostPort, which brackets an IPv6
// literal itself. A target pasted as "[2001:db8::1]" — the form every URL,
// every piece of documentation and every `ss -u` line writes it in — therefore
// becomes "[[2001:db8::1]]:161" and fails with
//
//	dial udp: address [[::1]]:11661: missing port in address
//
// which names neither the brackets nor the target. Measured against a live
// agent before this function existed; the unbracketed form worked all along.
//
// It does not read a port: SplitTarget does, and every dial goes through it.
func NormaliseTarget(target string) string {
	t := strings.TrimSpace(target)
	if len(t) >= 2 && t[0] == '[' && t[len(t)-1] == ']' {
		if inner := t[1 : len(t)-1]; IsIPLiteral(inner) {
			return inner
		}
	}
	return t
}

// SplitTarget reads the port a target names, if it names one: "10.0.0.5:1161",
// "switch-01:1161" and "[2001:db8::5]:1161" are that host at that port. Anything
// else — an address, a host name, a bare IPv6 literal, whose colons are not a
// port — is the host at the port given.
//
// A port the target names wins over the port field. This package used to refuse
// to split one, reasoning that the port is its own field and that overriding
// what someone typed there is worse than an error. What changed it: simulated
// devices on macOS all answer on 127.0.0.1, the one loopback address it
// configures, and differ by port alone — and a target is what tells devices
// apart. A port in the target is also the more specific of the two.
func SplitTarget(target string, port int) (string, int) {
	t := strings.TrimSpace(target)
	host, p, err := net.SplitHostPort(t)
	if err != nil || host == "" {
		return NormaliseTarget(t), port
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 {
		return NormaliseTarget(t), port
	}
	return host, n
}

// IsIPLiteral reports whether s is an IP address, zone and all.
//
// net.ParseIP rejects "fe80::1%eth0" — it has no place to put the zone — and
// a link-local address with a zone index is exactly how you reach a switch on
// the same segment, which is most of what this app talks to. Go's dialer
// understands the zone, so refusing it here would refuse it everywhere.
func IsIPLiteral(s string) bool {
	if i := strings.LastIndexByte(s, '%'); i > 0 {
		s = s[:i]
	}
	return net.ParseIP(s) != nil
}

// ListenAddress is the bind address for a UDP listener on every interface.
//
// The empty host is the wildcard, and Go opens a DUAL-STACK socket for it:
// AF_INET6 with IPV6_V6ONLY cleared, so IPv4 and IPv6 senders both arrive and
// an IPv4 peer is reported unmapped (127.0.0.1, not ::ffff:127.0.0.1).
//
// Written this way rather than "0.0.0.0" because the two behave identically —
// 0.0.0.0 is a wildcard too — and the numeric form reads like a deliberate
// choice to accept IPv4 only, which is how it gets "fixed" into one.
func ListenAddress(port int) string {
	return fmt.Sprintf(":%d", port)
}

// Nearest is where this computer finds what listens on an address, HOST:PORT: itself when
// that is every address it has.
func Nearest(listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", err
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "localhost"
	}
	return net.JoinHostPort(host, port), nil
}

// LastAddressIn returns the last IP address appearing in a line of text.
//
// Parsed rather than matched. An IPv6 address has several legal spellings and
// a regex that accepts them all accepts a great deal besides — the previous
// one accepted only `\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}`, so every hop of an
// IPv6 traceroute rendered with an empty address and no error. Splitting on
// the punctuation traceroute puts around addresses and asking net.ParseIP is
// both shorter and exactly right.
func LastAddressIn(line string) string {
	last := ""
	fields := strings.FieldsFunc(line, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '(' || r == ')' || r == ',' || r == '\r'
	})
	for _, f := range fields {
		f = strings.TrimSuffix(strings.TrimPrefix(f, "["), "]")
		if IsIPLiteral(f) {
			last = f
		}
	}
	return last
}

// ErrNotATarget is returned for something that cannot be a host.
var ErrNotATarget error = notATarget{}

// notATarget has a code, by which a window says it in its own language, a server's included.
type notATarget struct{}

func (notATarget) Error() string     { return "not an IP address or hostname" }
func (notATarget) ErrorCode() string { return "notATarget" }

// ValidTarget reports whether s can be handed to a program as a host.
//
// This exists because ping and traceroute are EXECUTED, and a value is passed
// as an argument rather than through a shell. There is no command injection —
// but there is option injection: measured, `tracert -d -w 2000 -h` answers
// "Une valeur doit être fournie pour l'option -h", so a target beginning with
// a dash is read as a flag and not as a host. No flag of tracert, traceroute
// or traceroute6 writes a file or runs anything, so the ceiling is low; the
// input is still one a person typed and one nothing checked.
//
// Deliberately a whitelist. A blacklist of "-" would let through the next
// shape somebody's traceroute treats specially, and every legitimate target is
// an address or a hostname.
func ValidTarget(s string) error {
	t := NormaliseTarget(s)
	if t == "" {
		return fmt.Errorf("%w: empty", ErrNotATarget)
	}
	if len(t) > 253 {
		return fmt.Errorf("%w: too long", ErrNotATarget)
	}
	if IsIPLiteral(t) {
		return nil
	}
	if isHostname(t) {
		return nil
	}
	return fmt.Errorf("%q is %w", s, ErrNotATarget)
}

// isHostname applies RFC 1123 host syntax.
//
// A leading dash is refused as a consequence of the rules rather than as a
// special case: a label may contain a hyphen and may not begin or end with
// one.
func isHostname(s string) bool {
	s = strings.TrimSuffix(s, ".")
	if s == "" {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			switch {
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-':
			// Underscore, which RFC 1123 forbids and the world uses anyway:
			// Microsoft DNS allows it by default, AD-integrated zones are full
			// of it, and /etc/hosts has no syntax rules at all. Refusing it
			// broke targets that worked, to guard against nothing — an
			// underscore is not an option character to any traceroute.
			case c == '_':
			default:
				return false
			}
		}
	}
	return true
}

// Pasted is the machine a text names: a page's address is often what is at hand, and its host
// is what is meant. A password in it goes no further.
func Pasted(text string) string {
	text = strings.TrimSpace(text)
	if _, page, ok := strings.Cut(text, "://"); ok {
		if text = page; strings.ContainsAny(page, "/?#") {
			text = page[:strings.IndexAny(page, "/?#")]
		}
		text = text[strings.LastIndex(text, "@")+1:]
	}
	return text
}
