//go:build !js

package network

import (
	"encoding/binary"
	"net/netip"
	"syscall"
)

// What the systems hand over of an answer, read apart from asking for it: the tests give
// every system's, on every system.

// What a router says of a datagram, by ICMP.
const (
	icmpUnreachable, icmpTimeExceeded     = 3, 11
	icmpv6Unreachable, icmpv6TimeExceeded = 1, 3
)

// icmpSaid is an ICMP message about a probe: an echo's answer, or a router's word on what
// it could not carry, which holds the beginning of it.
type icmpSaid struct {
	what string
	mtu  int
	// proto is the probe's protocol; a and b are an echo's identifier and sequence, or the
	// ports it left from and went to.
	proto int
	a, b  uint16
}

// The protocols' numbers.
const (
	protoICMP   = 1
	protoTCP    = 6
	protoUDP    = 17
	protoICMPv6 = 58
)

// unreachable is what a code of ICMP's "destination unreachable" comes to for a probe.
func unreachable(v6 bool, code byte) string {
	if v6 {
		switch code {
		case 0, 6:
			return PathNoNet
		case 1, 5:
			return PathFiltered
		case 3:
			return PathNoHost
		case 4:
			return PathEnd // nothing listens on the port, which is what was hoped for
		}
		return PathBarred
	}
	switch code {
	case 0, 5, 6, 11:
		return PathNoNet
	case 1, 7, 8, 12:
		return PathNoHost
	case 2, 3:
		return PathEnd
	case 4:
		return PathTooBig
	case 9, 10, 13:
		return PathFiltered
	}
	return PathBarred
}

// icmpWhat is what a message's type and code come to, false for one that is about nothing
// that was sent. info is what its header holds past them.
func icmpWhat(v6 bool, kind, code byte, info uint32) (what string, mtu int, ok bool) {
	if v6 {
		switch kind {
		case icmpv6Unreachable:
			return unreachable(true, code), 0, true
		case 2:
			return PathTooBig, int(min(info, 1<<16)), true
		case icmpv6TimeExceeded:
			return PathStep, 0, true
		}
		return "", 0, false
	}
	switch kind {
	case icmpUnreachable:
		if what = unreachable(false, code); what == PathTooBig {
			mtu = int(info & 0xffff)
		}
		return what, mtu, true
	case icmpTimeExceeded:
		return PathStep, 0, true
	}
	return "", 0, false
}

// parseICMP reads a message without its IP header.
func parseICMP(v6 bool, m []byte) (icmpSaid, bool) {
	if len(m) < 8 {
		return icmpSaid{}, false
	}
	if kind := m[0]; v6 && kind == 129 || !v6 && kind == 0 {
		s := icmpSaid{what: PathEnd, proto: protoICMP, a: binary.BigEndian.Uint16(m[4:]), b: binary.BigEndian.Uint16(m[6:])}
		if v6 {
			s.proto = protoICMPv6
		}
		return s, true
	}
	what, mtu, ok := icmpWhat(v6, m[0], m[1], binary.BigEndian.Uint32(m[4:]))
	if !ok {
		return icmpSaid{}, false
	}
	s := icmpSaid{what: what, mtu: mtu}
	// The probe as the router met it: its IP header, and eight octets at least.
	about := m[8:]
	if v6 {
		if len(about) < 48 || about[0]>>4 != 6 {
			return icmpSaid{}, false
		}
		s.proto, about = int(about[6]), about[40:]
	} else {
		if len(about) < 28 || about[0]>>4 != 4 {
			return icmpSaid{}, false
		}
		size := int(about[0]&15) * 4
		if size < 20 || len(about) < size+8 {
			return icmpSaid{}, false
		}
		s.proto, about = int(about[9]), about[size:]
	}
	if s.proto == protoICMP || s.proto == protoICMPv6 {
		about = about[4:]
	}
	s.a, s.b = binary.BigEndian.Uint16(about), binary.BigEndian.Uint16(about[2:])
	return s, true
}

// The states Windows gives an echo (ipexport.h, IP_STATUS).
const (
	winSuccess      = 0
	winNoNet        = 11002
	winNoHost       = 11003
	winNoProtocol   = 11004 // by IPv6, that it is prohibited
	winNoPort       = 11005
	winTooBig       = 11009
	winTimedOut     = 11010
	winStep         = 11013
	winReassembly   = 11014
	winUnreachable  = 11040
	winTimeExceeded = 11041
)

// windowsStatus is what one comes to. known is false for one that is no answer but this
// computer's own failure.
func windowsStatus(v6 bool, status uint32) (what string, known bool) {
	switch status {
	case winSuccess:
		return PathEnd, true
	case winTimedOut:
		return PathLost, true
	case winStep, winTimeExceeded:
		return PathStep, true
	case winReassembly:
		return PathLost, true
	case winNoNet:
		return PathNoNet, true
	case winNoHost:
		return PathNoHost, true
	case winNoProtocol:
		if v6 {
			return PathFiltered, true
		}
		return PathEnd, true
	case winNoPort:
		return PathEnd, true
	case winTooBig:
		return PathTooBig, true
	case winUnreachable:
		return PathBarred, true
	}
	return PathUnsent, false
}

// parseEchoReply reads the beginning of an ICMP_ECHO_REPLY, which is the same for programs
// of 32 bits and of 64: only what follows holds a pointer.
func parseEchoReply(b []byte) (from netip.Addr, status uint32, ok bool) {
	if len(b) < 12 {
		return netip.Addr{}, 0, false
	}
	return netip.AddrFrom4([4]byte(b[:4])), binary.LittleEndian.Uint32(b[4:]), true
}

// parseEchoReply6 reads an ICMPV6_ECHO_REPLY: an IPV6_ADDRESS_EX, which is packed — a port,
// a flow, the address in the network's order and its scope, 26 octets — then the status on
// its own alignment.
func parseEchoReply6(b []byte) (from netip.Addr, status uint32, ok bool) {
	if len(b) < 36 {
		return netip.Addr{}, 0, false
	}
	return netip.AddrFrom16([16]byte(b[6:22])), binary.LittleEndian.Uint32(b[28:]), true
}

// windowsAnswer is what a reply comes to, failed being the error of a call that gave none.
func windowsAnswer(v6 bool, reply []byte, failed uint32) pathAnswer {
	parse := parseEchoReply
	if v6 {
		parse = parseEchoReply6
	}
	from, status, ok := parse(reply)
	if failed != 0 && status != failed {
		// The call says it alone: the reply holds nothing, not even who.
		from, status = netip.Addr{}, failed
	}
	what, known := windowsStatus(v6, status)
	if !ok || !known {
		return pathAnswer{what: PathUnsent, err: syscall.Errno(status)}
	}
	if from.IsUnspecified() {
		from = netip.Addr{}
	}
	return pathAnswer{what: what, from: from}
}

// winOptions is an IP_OPTION_INFORMATION: a time to live, a type of service, flags, and the
// size of options there are none of, then a pointer to them on its own alignment.
func winOptions(hops int, whole bool, pointer int) []byte {
	b := make([]byte, 2*pointer)
	b[0] = byte(hops)
	if whole {
		b[2] = 2 // IP_FLAG_DF
	}
	return b
}

// echoRequest is an echo as it is sent, but for the checksum when the system makes it.
func echoRequest(v6 bool, id, seq uint16, size int) []byte {
	b := make([]byte, max(size-headers(v6)+8, 8))
	b[0] = 8
	if v6 {
		b[0] = 128
	}
	binary.BigEndian.PutUint16(b[4:], id)
	binary.BigEndian.PutUint16(b[6:], seq)
	if !v6 {
		sum := uint32(0)
		for i := 0; i+1 < len(b); i += 2 {
			sum += uint32(binary.BigEndian.Uint16(b[i:]))
		}
		for sum>>16 > 0 {
			sum = sum&0xffff + sum>>16
		}
		binary.BigEndian.PutUint16(b[2:], ^uint16(sum))
	}
	return b
}
