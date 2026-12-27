package network

import (
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"SnmpLens/pkg/netaddr"
)

// On Linux each probe has a socket of its own, and the system hands that socket whatever is
// said of what left by it (IP_RECVERR), for an echo and a connection as for a datagram. It
// takes no right, but for echoes: the kernel gives their sockets to the groups
// net.ipv4.ping_group_range names, which is everybody wherever systemd is.

// PathOffered is what this computer allows.
func PathOffered() PathOffer {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, unix.IPPROTO_ICMP)
	if err != nil {
		return PathOffer{Over: []string{PathUDP, PathTCP}}
	}
	_ = unix.Close(fd)
	return PathOffer{Over: []string{PathICMP, PathUDP, PathTCP}, Largest: true}
}

// pathSockets are the probes to one address.
type pathSockets struct {
	to   netip.Addr
	over string
	port int
	zone uint32
}

func openPath(to netip.Addr, over string, port int) (pathLink, error) {
	zone, err := zoneOf(to)
	if err != nil {
		return nil, err
	}
	s := &pathSockets{to: to, over: over, port: port, zone: zone}
	fd, err := s.open(pathPacket{hops: 1, size: pathSize})
	if err != nil {
		return nil, netaddr.EchoError(err)
	}
	_ = unix.Close(fd)
	return s, nil
}

func (s *pathSockets) close() {}

func (s *pathSockets) open(p pathPacket) (int, error) {
	family, proto := unix.AF_INET, 0
	kind := unix.SOCK_DGRAM
	switch {
	case s.over == PathTCP:
		kind = unix.SOCK_STREAM
	case s.over == PathICMP && s.to.Is6():
		proto = unix.IPPROTO_ICMPV6
	case s.over == PathICMP:
		proto = unix.IPPROTO_ICMP
	}
	options := [][3]int{{unix.IPPROTO_IP, unix.IP_RECVERR, 1}, {unix.IPPROTO_IP, unix.IP_TTL, p.hops}}
	if p.whole {
		// Neither cut in pieces nor held to what the system remembers of the way.
		options = append(options, [3]int{unix.IPPROTO_IP, unix.IP_MTU_DISCOVER, unix.IP_PMTUDISC_PROBE})
	}
	if s.to.Is6() {
		family = unix.AF_INET6
		options = [][3]int{{unix.IPPROTO_IPV6, unix.IPV6_RECVERR, 1}, {unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS, p.hops}}
		if p.whole {
			options = append(options, [3]int{unix.IPPROTO_IPV6, unix.IPV6_MTU_DISCOVER, unix.IPV6_PMTUDISC_PROBE},
				[3]int{unix.IPPROTO_IPV6, unix.IPV6_DONTFRAG, 1})
		}
	}
	fd, err := unix.Socket(family, kind|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, proto)
	if err != nil {
		return -1, os.NewSyscallError("socket", err)
	}
	for _, o := range options {
		if err := unix.SetsockoptInt(fd, o[0], o[1], o[2]); err != nil {
			_ = unix.Close(fd)
			return -1, os.NewSyscallError("setsockopt", err)
		}
	}
	return fd, nil
}

func (s *pathSockets) probe(ctx context.Context, p pathPacket) pathAnswer {
	fd, err := s.open(p)
	if err != nil {
		return pathAnswer{what: PathUnsent, err: err}
	}
	f := os.NewFile(uintptr(fd), "probe") // watched by the runtime, as it does not block
	defer f.Close()
	port := s.port
	if s.over == PathUDP {
		port = tracePort + p.hops - 1
	}
	var to unix.Sockaddr = &unix.SockaddrInet4{Port: port}
	if s.to.Is4() {
		to.(*unix.SockaddrInet4).Addr = s.to.As4()
	} else {
		to = &unix.SockaddrInet6{Port: port, ZoneId: s.zone, Addr: s.to.As16()}
	}
	at := time.Now()
	if err = unix.Connect(fd, to); err == nil && s.over != PathTCP {
		var data []byte
		if s.over == PathICMP {
			data = echoRequest(s.to.Is6(), 0, uint16(p.hops), p.size) // the system puts its own identifier
		} else {
			data = make([]byte, max(p.size-headers(s.to.Is6()), 0))
		}
		_, err = unix.Write(fd, data)
	}
	switch {
	case errors.Is(err, unix.EMSGSIZE):
		mtu, _ := unix.GetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_MTU)
		return pathAnswer{what: PathTooBig, mtu: mtu, took: time.Since(at)}
	case err != nil && !errors.Is(err, unix.EINPROGRESS) && !errors.Is(err, unix.ECONNREFUSED):
		return pathAnswer{what: PathUnsent, err: os.NewSyscallError("send", err)}
	}
	return s.hear(ctx, f, at, p.wait)
}

// hear waits for what is said of the probe that left by a socket.
func (s *pathSockets) hear(ctx context.Context, f *os.File, at time.Time, wait time.Duration) pathAnswer {
	_ = f.SetDeadline(at.Add(wait))
	defer context.AfterFunc(ctx, func() { _ = f.SetDeadline(time.Unix(1, 0)) })()
	raw, err := f.SyscallConn()
	if err != nil {
		return pathAnswer{what: PathUnsent, err: err}
	}
	ready := raw.Read
	if s.over == PathTCP {
		ready = raw.Write // which is what a connection that was made is ready for
	}
	var a pathAnswer
	heard := func(fd uintptr) (ok bool) {
		took := time.Since(at)
		if took > wait {
			return true // what comes now may be the answer to what the system sent again
		}
		if a, ok = s.said(int(fd)); ok {
			a.took = took
		}
		return ok
	}
	for time.Since(at) < wait && ctx.Err() == nil {
		if err := ready(heard); err == nil {
			return a
		} else if errors.Is(err, os.ErrDeadlineExceeded) {
			break
		}
		// The runtime says of a socket that has nothing but an error to give that it cannot
		// be waited for. The error is what is wanted.
		if _ = raw.Control(func(fd uintptr) { heard(fd) }); a.what != PathLost {
			return a
		}
		pause(ctx, 5*time.Millisecond)
	}
	return pathAnswer{}
}

// said is what a socket has to say of its probe, false while it is nothing.
func (s *pathSockets) said(fd int) (pathAnswer, bool) {
	var body, about [512]byte
	for {
		_, n, _, _, err := unix.Recvmsg(fd, body[:], about[:], unix.MSG_ERRQUEUE)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			break
		}
		list, err := unix.ParseSocketControlMessage(about[:n])
		if err != nil {
			continue
		}
		for _, m := range list {
			if a, ok := s.word(m); ok {
				return a, true
			}
		}
	}
	host := s.to.WithZone("")
	if s.over == PathTCP {
		return tcpAnswer(fd, host)
	}
	// Whatever comes back is the host's: its echo, or what listens on the port.
	if _, from, err := unix.Recvfrom(fd, body[:], 0); err == nil {
		switch from := from.(type) {
		case *unix.SockaddrInet4:
			host = netip.AddrFrom4(from.Addr)
		case *unix.SockaddrInet6:
			host = netip.AddrFrom16(from.Addr)
		}
		return pathAnswer{what: PathEnd, from: host}, true
	}
	return pathAnswer{}, false
}

// word reads who said what of a probe: struct sock_extended_err, then the address of
// whoever said it as a sockaddr (ip(7), IP_RECVERR).
func (s *pathSockets) word(m unix.SocketControlMessage) (pathAnswer, bool) {
	what, mtu, from, ok := extendedError(m.Header.Level, m.Header.Type, m.Data)
	if !ok {
		return pathAnswer{}, false
	}
	if s.over == PathTCP && what == PathEnd {
		// A port nothing listens on is refused by a reset. Said by ICMP it is a firewall, the
		// host's own or another's.
		what = PathFiltered
		if from == s.to.WithZone("") {
			what = PathClosed
		}
	}
	return pathAnswer{what: what, from: from, mtu: mtu}, true
}

func extendedError(level, kind int32, b []byte) (what string, mtu int, from netip.Addr, ok bool) {
	const said = 16 // the size of the first
	v4 := level == unix.IPPROTO_IP && kind == unix.IP_RECVERR
	v6 := level == unix.IPPROTO_IPV6 && kind == unix.IPV6_RECVERR
	if !v4 && !v6 || len(b) < said+2 {
		return "", 0, from, false
	}
	family, who := binary.NativeEndian.Uint16(b[said:]), b[said:]
	switch origin := b[4]; {
	case v4 && origin == unix.SO_EE_ORIGIN_ICMP && family == unix.AF_INET && len(who) >= 8:
		from = netip.AddrFrom4([4]byte(who[4:8]))
	case v6 && origin == unix.SO_EE_ORIGIN_ICMP6 && family == unix.AF_INET6 && len(who) >= 24:
		from = netip.AddrFrom16([16]byte(who[8:24]))
	default:
		return "", 0, from, false
	}
	what, mtu, ok = icmpWhat(v6, b[5], b[6], binary.NativeEndian.Uint32(b[8:]))
	return what, mtu, from, ok
}
