package native

import (
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"gioui.org/widget"
)

// anonymizer is Anonymous Mode: utils/anonymize.js and utils/ipText.js
// ported. Whether it is on lives in this window's memory and nowhere else,
// so every start begins with it off, as settingsStore forces anonymousMode
// to false on load; and the labels it gives are this process's, so the same
// address reads as the same Device-N until the window closes.
//
// It masks what is DRAWN, never what is sent or written: a request still goes
// to the address, and a document keeps what was typed.
type anonymizer struct {
	on bool

	mu      sync.Mutex
	ips     map[string]string
	hosts   map[string]string
	nextIP  int
	nextHst int
}

// ip is anonymizeIp: a stable "Device-N" for an address.
func (a *anonymizer) ip(addr string) string {
	if addr == "" {
		return addr
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ips == nil {
		a.ips = map[string]string{}
	}
	if l, ok := a.ips[addr]; ok {
		return l
	}
	a.nextIP++
	l := "Device-" + strconv.Itoa(a.nextIP)
	a.ips[addr] = l
	return l
}

// host is anonymizeHost: a stable "Host-N" for a name.
func (a *anonymizer) host(name string) string {
	if name == "" {
		return name
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hosts == nil {
		a.hosts = map[string]string{}
	}
	if l, ok := a.hosts[name]; ok {
		return l
	}
	a.nextHst++
	l := "Host-" + strconv.Itoa(a.nextHst)
	a.hosts[name] = l
	return l
}

// text is anonymizeText: every address in free text, of either family,
// replaced by its label.
func (a *anonymizer) text(s string) string { return replaceAddresses(s, a.ip) }

// cidr is anonymizeCidr: the network masked, the prefix length kept.
func (a *anonymizer) cidr(s string) string {
	if s == "" {
		return s
	}
	addr, prefix, ok := strings.Cut(s, "/")
	if ok && prefix != "" {
		return a.ip(addr) + "/" + prefix
	}
	return a.ip(addr)
}

// The masks below are the same whatever was masked, as the webview's are.

// maskString is maskString: a community, a user name, an engine ID.
func maskString(s string) string {
	if s == "" {
		return s
	}
	return "••••••"
}

// maskMac keeps the vendor's prefix: the OUI says who made the card, the rest
// says which card it is.
func maskMac(mac string) string {
	if mac == "" {
		return mac
	}
	parts := strings.Split(mac, ":")
	if len(parts) == 6 {
		return strings.Join(append(parts[:3:3], "••", "••", "••"), ":")
	}
	return "••:••:••:••:••:••"
}

// maskSysDescr hides a device's description, which names its model.
func maskSysDescr(s string) string {
	if s == "" {
		return s
	}
	return "[device description]"
}

// maskVendor hides a device's vendor, which names its make as plainly.
func maskVendor(s string) string {
	if s == "" {
		return s
	}
	return "[vendor]"
}

// addressCandidate is ipText.js's CANDIDATE: a run that could be an address,
// matched loosely and validated before it is believed.
var addressCandidate = regexp.MustCompile(`(?:[0-9A-Fa-f]{0,4}:){2,}[0-9A-Fa-f]{0,4}(?:\.\d{1,3}){0,3}(?:%[A-Za-z0-9._~-]+)?|\d{1,3}(?:\.\d{1,3}){3}`)

// isIPv4 says whether s is a dotted quad with four octets in range.
func isIPv4(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if p == "" || len(p) > 3 || !allDigits(p) {
			return false
		}
		if n, _ := strconv.Atoi(p); n > 255 {
			return false
		}
	}
	return true
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func isHexGroup(s string) bool {
	if s == "" || len(s) > 4 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

// isIPv6 says whether s is an IPv6 address, compressed, zoned or ending in a
// dotted quad.
func isIPv6(s string) bool {
	addr, _, _ := strings.Cut(s, "%")
	if !strings.Contains(addr, ":") {
		return false
	}
	halves := strings.Split(addr, "::")
	if len(halves) > 2 {
		return false
	}
	split := func(part string) []string {
		if part == "" {
			return nil
		}
		return strings.Split(part, ":")
	}
	groups := split(halves[0])
	if len(halves) == 2 {
		groups = append(groups, split(halves[1])...)
	}
	// A trailing dotted quad (::ffff:192.0.2.1) stands for two groups.
	count := len(groups)
	hex := groups
	if n := len(groups); n > 0 && strings.Contains(groups[n-1], ".") {
		if !isIPv4(groups[n-1]) {
			return false
		}
		count++
		hex = groups[:n-1]
	}
	for _, g := range hex {
		if !isHexGroup(g) {
			return false
		}
	}
	// Compressed, the elision must stand for at least one group.
	if len(halves) == 2 {
		return count <= 7
	}
	return count == 8
}

// replaceAddresses is ipText.js's: every address in text replaced by
// fn(address). An OID is left alone — 1.3.6.1.2.1.1.1.0 holds 1.3.6.1, a
// valid dotted quad — so a match that goes on as digits on either side is
// part of a longer run, not an address.
func replaceAddresses(text string, fn func(string) string) string {
	if text == "" {
		return text
	}
	var b strings.Builder
	last := 0
	for _, m := range addressCandidate.FindAllStringIndex(text, -1) {
		match := text[m[0]:m[1]]
		var with string
		switch {
		case isIPv6(match):
			with = fn(match)
		case !isIPv4(match):
			continue
		case m[0] >= 2 && text[m[0]-1] == '.' && isDigit(text[m[0]-2]):
			continue
		case m[1]+1 < len(text) && text[m[1]] == '.' && isDigit(text[m[1]+1]):
			continue
		default:
			with = fn(match)
		}
		b.WriteString(text[last:m[0]])
		b.WriteString(with)
		last = m[1]
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// What the views draw goes through these, which are the webview's
// `$anonMode ? mask(x) : x` written once.

// shownTarget is displayTarget: in Anonymous Mode the target's anonymous
// label, which wins over its own label — a label names a site at least as
// plainly as an address — else its label, else its address.
func (a *anonymizer) shownTarget(labels map[string]string, addr string) string {
	if a.on {
		return a.ip(addr)
	}
	return cmpOr(labels[addr], addr)
}

// shownAddr is an address as drawn: targetTitle, a hop, a source.
func (a *anonymizer) shownAddr(addr string) string {
	if a.on {
		return a.ip(addr)
	}
	return addr
}

// shownHost is a device's or a station's name as drawn.
func (a *anonymizer) shownHost(name string) string {
	if a.on {
		return a.host(name)
	}
	return name
}

// shownText is free text as drawn: a summary, a message, an error.
func (a *anonymizer) shownText(s string) string {
	if a.on {
		return a.text(s)
	}
	return s
}

// namesSaid are the names in what the system or a machine says: what was looked up, and whatever
// has the look of a name of the DNS.
var namesSaid = regexp.MustCompile(`(?i)\blookup [^\s:]+|(?:[a-z0-9_-]+\.)+[a-z][a-z0-9-]*[a-z0-9]`)

// shownSaid is what the system says of what went wrong, or a machine of itself, as drawn: the
// names are hidden in it as the addresses are.
func (a *anonymizer) shownSaid(s string) string {
	if !a.on {
		return s
	}
	return namesSaid.ReplaceAllStringFunc(a.text(s), func(found string) string {
		before, name, ok := strings.Cut(found, " ")
		if !ok {
			return a.host(found)
		}
		return before + " " + a.host(strings.TrimSuffix(name, "."))
	})
}

// shownAt is a host or an address with its port as drawn, and with what it is reached by when
// that is said before it, as tls://logs.example.com:6514.
func (a *anonymizer) shownAt(s string) string {
	if !a.on {
		return s
	}
	by, at := "", s
	if i := strings.Index(s, "://"); i >= 0 {
		by, at = s[:i+3], s[i+3:]
	}
	if masked := a.text(at); masked != at {
		return by + masked
	}
	host, port, err := net.SplitHostPort(at)
	if err != nil {
		return by + a.host(at)
	}
	return by + net.JoinHostPort(a.host(host), port)
}

// param is a text among an event's params, masked: those that name computers are names
// where the others hold addresses.
func (a *anonymizer) param(key, s string) string {
	switch key {
	case "server", "computer":
		return a.shownAt(s)
	case "servers":
		names := strings.Split(s, ", ")
		for i := range names {
			names[i] = a.shownAt(names[i])
		}
		return strings.Join(names, ", ")
	case "devices":
		// Each is an address, with the name it gives itself in brackets.
		list := strings.Split(s, ", ")
		for i, d := range list {
			addr, name, named := strings.Cut(d, " (")
			if _, err := netip.ParseAddr(addr); err != nil {
				if d != "…" {
					list[i] = a.host(d) // a piece of a name with a comma in it
				}
				continue
			}
			if list[i] = a.ip(addr); named {
				list[i] += " (" + a.host(strings.TrimSuffix(name, ")")) + ")"
			}
		}
		return strings.Join(list, ", ")
	}
	return a.text(s)
}

// shownSecret is a community, a user name or an engine ID as drawn.
func (a *anonymizer) shownSecret(s string) string {
	if a.on {
		return maskString(s)
	}
	return s
}

// shownDescr is a sysDescr as drawn.
func (a *anonymizer) shownDescr(s string) string {
	if a.on {
		return maskSysDescr(s)
	}
	return s
}

// shownVendor is a device's vendor as drawn.
func (a *anonymizer) shownVendor(s string) string {
	if a.on {
		return maskVendor(s)
	}
	return s
}

// shownMac is a MAC address as drawn.
func (a *anonymizer) shownMac(s string) string {
	if a.on {
		return maskMac(s)
	}
	return s
}

// shownCard is a network card's name as drawn: Linux names one that is plugged into USB after
// its MAC address.
func (a *anonymizer) shownCard(name string) string {
	if a.on && len(name) == 15 && strings.HasPrefix(name, "enx") {
		return name[:9] + "••••••"
	}
	return name
}

// shownAs is a target named by a label worked out before: the label, or in
// Anonymous Mode the address's anonymous one.
func (a *anonymizer) shownAs(addr, label string) string {
	if a.on {
		return a.ip(addr)
	}
	return label
}

// anonMask hides what a field holds while Anonymous Mode is on, as the
// webview turns a community's or a user name's input into a password one;
// off, the field shows what is typed again.
func (a *anonymizer) anonMask(eds ...*widget.Editor) {
	var r rune
	if a.on {
		r = '•'
	}
	for _, ed := range eds {
		if ed.Mask != r {
			ed.Mask = r
		}
	}
}

// mapStrings is each of list through f, in a new slice.
func mapStrings(list []string, f func(string) string) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = f(s)
	}
	return out
}
