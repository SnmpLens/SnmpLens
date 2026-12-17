package ipscan

import (
	"bufio"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// The neighbour tables are read as the system writes them, IPv4's: Linux's
// /proc/net/arp, and the arp command's on macOS, the BSDs and Windows. Each
// reader is pure, held to samples by the tests.

// parseProcARP reads /proc/net/arp: an address, the hardware type, the flags,
// the hardware address. An entry whose flags lack ATF_COM (0x2) is one the
// kernel is still resolving.
func parseProcARP(text string) map[netip.Addr]string {
	out := map[netip.Addr]string{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 {
			continue
		}
		a, err := netip.ParseAddr(f[0])
		if err != nil {
			continue
		}
		flags, err := strconv.ParseUint(strings.TrimPrefix(f[2], "0x"), 16, 32)
		if err != nil || flags&0x2 == 0 {
			continue
		}
		if mac, ok := normaliseMAC(f[3]); ok {
			out[a] = mac
		}
	}
	return out
}

// parseArpAN reads `arp -an` as macOS and the BSDs print it:
// "? (192.168.1.1) at 0:11:22:33:44:55 on en0 ifscope [ethernet]".
func parseArpAN(text string) map[netip.Addr]string {
	out := map[netip.Addr]string{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := sc.Text()
		from, to := strings.IndexByte(line, '('), strings.IndexByte(line, ')')
		at := strings.Index(line, ") at ")
		if from < 0 || to < from || at < 0 {
			continue
		}
		a, err := netip.ParseAddr(line[from+1 : to])
		if err != nil {
			continue
		}
		rest := strings.Fields(line[at+len(") at "):])
		if len(rest) == 0 {
			continue
		}
		if mac, ok := normaliseMAC(rest[0]); ok {
			out[a] = mac
		}
	}
	return out
}

// parseArpA reads `arp -a` as Windows prints it: under each interface, an
// address, a hardware address in dashes and a type, whose word is the
// system's language — so only the first two are read.
func parseArpA(text string) map[netip.Addr]string {
	out := map[netip.Addr]string{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		a, err := netip.ParseAddr(f[0])
		if err != nil {
			continue
		}
		if mac, ok := normaliseMAC(f[1]); ok {
			out[a] = mac
		}
	}
	return out
}

// normaliseMAC writes a hardware address as six pairs in lower case with
// colons, whichever way the system wrote it — "0:11:2:..." on macOS, dashes on
// Windows — and refuses what is no station's: all zeros, the broadcast, a
// multicast address.
func normaliseMAC(s string) (string, bool) {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ':' || r == '-' })
	if len(parts) != 6 {
		return "", false
	}
	for i, p := range parts {
		if len(p) == 1 {
			parts[i] = "0" + p
		}
	}
	hw, err := net.ParseMAC(strings.Join(parts, ":"))
	if err != nil || len(hw) != 6 {
		return "", false
	}
	if hw[0]&1 == 1 {
		return "", false // multicast, the broadcast among them
	}
	zero := true
	for _, b := range hw {
		zero = zero && b == 0
	}
	if zero {
		return "", false
	}
	return hw.String(), true
}
