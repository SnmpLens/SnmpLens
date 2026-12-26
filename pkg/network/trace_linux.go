package network

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"SnmpLens/pkg/netaddr"
)

// On Linux SnmpLens finds the way itself. A datagram is sent whose time to live runs out at
// the router looked for; that one says so to the computer it came from, and the system hands
// what it was told to the socket the datagram left by (IP_RECVERR, as tracepath has it). It
// takes no right and no program: a server is often installed without traceroute, and a
// container or a Flatpak has none.

const (
	traceHops   = 30
	traceProbes = 3
	// traceAhead is how many hops are asked at once, so that routers which say nothing
	// cost their wait once for that many of them.
	traceAhead = 5
	// tracePort is the first of the ports the datagrams go to, one for each: nothing
	// listens there, and the host at the end says so, which is how it is known.
	tracePort = 33434
	// traceWait is how long a datagram waits for its answer; once another of its hop was
	// answered, some ten times what that one took, and traceNear at least.
	traceWait = 2 * time.Second
	traceNear = 500 * time.Millisecond
	// traceLook is how often the person is looked at who may have stopped it.
	traceLook = 100 * time.Millisecond
)

// traceLink is what the datagrams leave by, and what is said of them comes back by.
type traceLink interface {
	// send has one leave for a port with a time to live of so many hops.
	send(hops, port int) error
	// wait returns when there is something to read, or once most has passed.
	wait(most time.Duration)
	// read is the next answer, false when there is none.
	read() (traceAnswer, bool)
}

// traceAnswer is what a router said of the datagram that went to port, and whether the way
// ends there.
type traceAnswer struct {
	port int
	from netip.Addr
	end  bool
}

// tracing is a route being found.
type tracing struct {
	link   traceLink
	probes [traceHops * traceProbes]traceProbe
	sent   int
	// end is the hop the way ends at, as far as is known.
	end int
}

// traceProbe is one datagram, and the answer to it when from is valid.
type traceProbe struct {
	at   time.Time
	took time.Duration
	from netip.Addr
}

func trace(ctx context.Context, target string, each func(TracerouteHop)) error {
	to, err := addressOf(ctx, target)
	if err != nil {
		return fmt.Errorf("resolve target: %w", err)
	}
	sock, err := openTrace(to)
	if err != nil {
		return err
	}
	defer sock.close()
	return follow(ctx, sock, each)
}

// follow gives the hops one after the other, each as soon as nothing more is waited for
// from it.
func follow(ctx context.Context, link traceLink, each func(TracerouteHop)) error {
	t := &tracing{link: link, end: traceHops}
	for hop := 0; hop < t.end; {
		if err := t.send(hop); err != nil {
			return err
		}
		link.wait(traceLook)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		t.read()
		for now := time.Now(); hop < t.end && t.known(hop, now); hop++ {
			each(t.hop(hop))
		}
	}
	return nil
}

// addressOf is the address of a target, the IPv4 one first when it has both.
func addressOf(ctx context.Context, target string) (netip.Addr, error) {
	target = netaddr.NormaliseTarget(target)
	if a, err := netip.ParseAddr(target); err == nil {
		return a.Unmap(), nil
	}
	list, err := net.DefaultResolver.LookupNetIP(ctx, "ip", target)
	if err != nil {
		return netip.Addr{}, err
	}
	for _, a := range list {
		if a.Unmap().Is4() {
			return a.Unmap(), nil
		}
	}
	if len(list) == 0 {
		return netip.Addr{}, &net.DNSError{Err: "no such host", Name: target, IsNotFound: true}
	}
	return list[0], nil
}

// send has the hops up to traceAhead past the first that is not known asked.
func (t *tracing) send(hop int) error {
	for ; t.sent < min(hop+traceAhead, t.end)*traceProbes; t.sent++ {
		if err := t.link.send(t.sent/traceProbes+1, tracePort+t.sent); err != nil {
			return fmt.Errorf("send: %w", err)
		}
		t.probes[t.sent].at = time.Now()
	}
	return nil
}

// read takes the answers there are.
func (t *tracing) read() {
	for {
		a, ok := t.link.read()
		if !ok {
			return
		}
		i := a.port - tracePort
		if i < 0 || i >= t.sent {
			continue
		}
		if a.end {
			t.end = min(t.end, i/traceProbes+1)
		}
		if p := &t.probes[i]; !p.from.IsValid() {
			p.from, p.took = a.from, time.Since(p.at)
		}
	}
}

// known says that a hop was asked, and that nothing more is waited for from it.
func (t *tracing) known(hop int, now time.Time) bool {
	if (hop+1)*traceProbes > t.sent {
		return false
	}
	list := t.probes[hop*traceProbes : (hop+1)*traceProbes]
	wait := traceWait
	for _, p := range list {
		if p.from.IsValid() {
			wait = min(wait, max(10*p.took, traceNear))
		}
	}
	for _, p := range list {
		if !p.from.IsValid() && now.Sub(p.at) < wait {
			return false
		}
	}
	return true
}

func (t *tracing) hop(hop int) TracerouteHop {
	h := TracerouteHop{Hop: hop + 1, Timeout: true}
	for i, took := range []*string{&h.RTT1, &h.RTT2, &h.RTT3} {
		*took = "*"
		if p := t.probes[hop*traceProbes+i]; p.from.IsValid() {
			*took = strconv.FormatFloat(millis(p.took), 'f', 3, 64) + " ms"
			if h.Timeout {
				h.IP, h.Timeout = p.from.String(), false
			}
		}
	}
	return h
}

// traceSocket sends the datagrams, and reads what became of them.
type traceSocket struct {
	fd int
	to netip.Addr
	// level and ttl are where the family keeps the time to live.
	level, ttl int
	zone       uint32
}

func openTrace(to netip.Addr) (*traceSocket, error) {
	s := &traceSocket{to: to, level: unix.IPPROTO_IP, ttl: unix.IP_TTL}
	family, told := unix.AF_INET, unix.IP_RECVERR
	if to.Is6() {
		family, told = unix.AF_INET6, unix.IPV6_RECVERR
		s.level, s.ttl = unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS
		if z := to.Zone(); z != "" {
			if i, err := net.InterfaceByName(z); err == nil {
				s.zone = uint32(i.Index)
			} else if n, err := strconv.ParseUint(z, 10, 32); err == nil {
				s.zone = uint32(n)
			} else {
				return nil, fmt.Errorf("no network interface is called %q here", z)
			}
		}
	}
	fd, err := unix.Socket(family, unix.SOCK_DGRAM|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("socket: %w", err)
	}
	s.fd = fd
	if err := unix.SetsockoptInt(fd, s.level, told, 1); err != nil {
		s.close()
		return nil, fmt.Errorf("socket: %w", err)
	}
	return s, nil
}

func (s *traceSocket) close() { _ = unix.Close(s.fd) }

func (s *traceSocket) send(hops, port int) error {
	if err := unix.SetsockoptInt(s.fd, s.level, s.ttl, hops); err != nil {
		return err
	}
	var to unix.Sockaddr = &unix.SockaddrInet4{Port: port}
	if s.to.Is4() {
		to.(*unix.SockaddrInet4).Addr = s.to.As4()
	} else {
		to = &unix.SockaddrInet6{Port: port, ZoneId: s.zone, Addr: s.to.As16()}
	}
	// What became of an earlier datagram is said by the next call, whatever it is, which
	// then does nothing: a datagram that does not leave is sent again, more times than
	// there are others on their way.
	var err error
	for range traceAhead*traceProbes + 1 {
		if err = unix.Sendto(s.fd, make([]byte, 32), 0, to); err == nil {
			return nil
		}
	}
	return err
}

func (s *traceSocket) wait(most time.Duration) {
	// Errors are told of without being asked for.
	_, _ = unix.Poll([]unix.PollFd{{Fd: int32(s.fd)}}, int(most.Milliseconds()))
}

func (s *traceSocket) read() (traceAnswer, bool) {
	var body, about [512]byte
	for {
		_, n, _, to, err := unix.Recvmsg(s.fd, body[:], about[:], unix.MSG_ERRQUEUE)
		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case err != nil:
			// Nothing is left in the queue: what the socket still says of it is let go of, or
			// wait would return at once for ever.
			_, _ = unix.GetsockoptInt(s.fd, unix.SOL_SOCKET, unix.SO_ERROR)
			return traceAnswer{}, false
		}
		list, err := unix.ParseSocketControlMessage(about[:n])
		if err != nil {
			continue
		}
		for _, m := range list {
			if a, ok := traceError(m); ok {
				switch to := to.(type) {
				case *unix.SockaddrInet4:
					a.port = to.Port
				case *unix.SockaddrInet6:
					a.port = to.Port
				}
				return a, true
			}
		}
	}
}

// What a router says of a datagram, by ICMP.
const (
	icmpUnreachable, icmpTimeExceeded     = 3, 11
	icmpv6Unreachable, icmpv6TimeExceeded = 1, 3
)

// traceError reads who said what: struct sock_extended_err, then the address of whoever
// said it as a sockaddr (ip(7), IP_RECVERR).
func traceError(m unix.SocketControlMessage) (traceAnswer, bool) {
	const said = 16 // the size of the first
	v4 := m.Header.Level == unix.IPPROTO_IP && m.Header.Type == unix.IP_RECVERR
	v6 := m.Header.Level == unix.IPPROTO_IPV6 && m.Header.Type == unix.IPV6_RECVERR
	if !v4 && !v6 || len(m.Data) < said+2 {
		return traceAnswer{}, false
	}
	origin, kind, from := m.Data[4], m.Data[5], m.Data[said:]
	switch family := binary.NativeEndian.Uint16(from); {
	case v4 && origin == unix.SO_EE_ORIGIN_ICMP && family == unix.AF_INET && len(from) >= 8:
		if kind == icmpTimeExceeded || kind == icmpUnreachable {
			return traceAnswer{from: netip.AddrFrom4([4]byte(from[4:8])), end: kind == icmpUnreachable}, true
		}
	case v6 && origin == unix.SO_EE_ORIGIN_ICMP6 && family == unix.AF_INET6 && len(from) >= 24:
		if kind == icmpv6TimeExceeded || kind == icmpv6Unreachable {
			return traceAnswer{from: netip.AddrFrom16([16]byte(from[8:24])), end: kind == icmpv6Unreachable}, true
		}
	}
	return traceAnswer{}, false
}
