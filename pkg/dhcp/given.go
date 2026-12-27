package dhcp

import (
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// lease is what a system's client wrote of an address it was given, whatever the names it
// uses: the server that gave it, the mask, and when it ends.
func lease(card string, of func(name string) string, names leaseNames) (Given, bool) {
	a, err := netip.ParseAddr(of(names.address))
	if err != nil || !a.Is4() {
		return Given{}, false
	}
	bits := 32
	if m, err := netip.ParseAddr(of(names.mask)); err == nil && m.Is4() {
		b := m.As4()
		if ones, size := net.IPMask(b[:]).Size(); size == 32 {
			bits = ones
		}
	} else if n, err := strconv.Atoi(of(names.mask)); err == nil && n >= 0 && n <= 32 {
		bits = n
	}
	g := Given{Card: card, Address: netip.PrefixFrom(a, bits)}
	if s, err := netip.ParseAddr(of(names.server)); err == nil {
		g.Server = s
	}
	return g, true
}

type leaseNames struct{ address, mask, server string }

// networkd reads a lease as systemd-networkd keeps it: a name and its value a line. The lease
// began when the file was written.
func networkd(card, text string, written time.Time) (Given, bool) {
	values := map[string]string{}
	for line := range strings.Lines(text) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok && !strings.HasPrefix(k, "#") {
			values[k] = v
		}
	}
	g, ok := lease(card, func(n string) string { return values[n] }, leaseNames{"ADDRESS", "NETMASK", "SERVER_ADDRESS"})
	if n, err := strconv.Atoi(values["LIFETIME"]); ok && err == nil && n > 0 {
		g.Until = written.Add(time.Duration(n) * time.Second)
	}
	return g, ok
}

// packet reads what macOS's ipconfig getpacket prints: a field a line, with "name = value"
// or, for an option, "name (type): value".
func packet(card, text string) (Given, bool) {
	values := map[string]string{}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if k, v, ok := strings.Cut(line, " = "); ok {
			values[strings.TrimSpace(k)] = strings.TrimSpace(v)
			continue
		}
		if k, v, ok := strings.Cut(line, "): "); ok {
			name, _, _ := strings.Cut(k, " (")
			values[name] = strings.TrimSpace(v)
		}
	}
	return lease(card, func(n string) string { return values[n] }, leaseNames{"yiaddr", "subnet_mask", "server_identifier"})
}
