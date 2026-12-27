//go:build unix

package network

import (
	"context"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"sync"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"
)

// macOS says nothing of a probe to the socket it left by, but gives every ICMP message that
// comes to the computer to every ICMP socket, those that take no right included (rip_input
// and icmp6_rip6_input, in XNU's raw_ip.c and icmp6.c, look at no socket's type). So one of
// them listens for all the probes, whatever they are made of, and each is known by what the
// message holds of it. Linux builds this too, for its tests: a raw socket hears the same.

// tracePort is the first of the ports datagrams go to: nothing listens there, and the host
// at the end says so, which is how it is known.
const tracePort = 33434

// pathListener is that socket, and the probes nothing has been heard of yet.
type pathListener struct {
	to   netip.Addr
	over string
	port int
	zone uint32
	conn *icmp.PacketConn
	raw  bool
	id   uint16
	// sending keeps a time to live with the echo it is for.
	sending sync.Mutex

	mu      sync.Mutex
	seq     uint16
	waiting map[pathKey]chan pathAnswer
}

// pathKey is what a probe is known by: its protocol, then an echo's identifier and
// sequence, or the ports it leaves from and goes to.
type pathKey struct {
	proto int
	a, b  uint16
}

// listenPath listens on a kind of socket: "udp4" and "udp6" take no right, "ip4:icmp" and
// "ip6:ipv6-icmp" are raw.
func listenPath(network string, to netip.Addr, over string, port int) (*pathListener, error) {
	zone, err := zoneOf(to)
	if err != nil {
		return nil, err
	}
	conn, err := icmp.ListenPacket(network, "")
	if err != nil {
		return nil, err
	}
	l := &pathListener{
		to: to, over: over, port: port, zone: zone, conn: conn, raw: network[:2] == "ip",
		id: uint16(rand.Uint32()), waiting: map[pathKey]chan pathAnswer{},
	}
	go l.listen()
	return l, nil
}

func (l *pathListener) close() { _ = l.conn.Close() }

func (l *pathListener) listen() {
	b := make([]byte, 1<<16)
	for {
		n, from, err := l.conn.ReadFrom(b)
		if err != nil {
			return
		}
		said, ok := parseICMP(l.to.Is6(), b[:n])
		if !ok {
			continue
		}
		a := pathAnswer{what: said.what, mtu: said.mtu}
		switch from := from.(type) {
		case *net.UDPAddr:
			a.from, _ = netip.AddrFromSlice(from.IP)
		case *net.IPAddr:
			a.from, _ = netip.AddrFromSlice(from.IP)
		}
		a.from = a.from.Unmap()
		l.mu.Lock()
		c := l.waiting[pathKey{said.proto, said.a, said.b}]
		l.mu.Unlock()
		select {
		case c <- a: // nobody waits on none
		default:
		}
	}
}

// expect has what is heard of a probe given to the channel until forgotten.
func (l *pathListener) expect(k pathKey) (heard chan pathAnswer, forget func()) {
	heard = make(chan pathAnswer, 1)
	l.mu.Lock()
	l.waiting[k] = heard
	l.mu.Unlock()
	return heard, func() {
		l.mu.Lock()
		delete(l.waiting, k)
		l.mu.Unlock()
	}
}

func (l *pathListener) probe(ctx context.Context, p pathPacket) pathAnswer {
	ctx, enough := context.WithTimeout(ctx, p.wait)
	defer enough()
	var a pathAnswer
	switch l.over {
	case PathICMP:
		a = l.echo(ctx, p)
	case PathUDP:
		a = l.datagram(ctx, p)
	default:
		a = l.connection(ctx, p)
	}
	if l.over == PathTCP && a.what == PathEnd { // said by ICMP: see pathSockets.word
		a.what = PathFiltered
		if a.from == l.to.WithZone("") {
			a.what = PathClosed
		}
	}
	return a
}

func waitFor(ctx context.Context, at time.Time, heard <-chan pathAnswer) pathAnswer {
	select {
	case a := <-heard:
		a.took = time.Since(at)
		return a
	case <-ctx.Done():
		return pathAnswer{}
	}
}

func (l *pathListener) echo(ctx context.Context, p pathPacket) pathAnswer {
	l.mu.Lock()
	l.seq++
	seq := l.seq
	l.mu.Unlock()
	proto := protoICMP
	if l.to.Is6() {
		proto = protoICMPv6
	}
	heard, forget := l.expect(pathKey{proto, l.id, seq})
	defer forget()
	var to net.Addr = &net.UDPAddr{IP: l.to.AsSlice(), Zone: l.to.Zone()}
	if l.raw {
		to = &net.IPAddr{IP: l.to.AsSlice(), Zone: l.to.Zone()}
	}
	l.sending.Lock()
	err := l.hops(p.hops)
	at := time.Now()
	if err == nil {
		_, err = l.conn.WriteTo(echoRequest(l.to.Is6(), l.id, seq, p.size), to)
	}
	l.sending.Unlock()
	if err != nil {
		return pathAnswer{what: PathUnsent, err: err}
	}
	return waitFor(ctx, at, heard)
}

func (l *pathListener) hops(n int) error {
	if l.to.Is6() {
		return l.conn.IPv6PacketConn().SetHopLimit(n)
	}
	return l.conn.IPv4PacketConn().SetTTL(n)
}

func (l *pathListener) datagram(ctx context.Context, p pathPacket) pathAnswer {
	port := tracePort + p.hops - 1
	c, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: l.to.AsSlice(), Zone: l.to.Zone(), Port: port})
	if err != nil {
		return pathAnswer{what: PathUnsent, err: err}
	}
	defer c.Close()
	if l.to.Is6() {
		err = ipv6.NewConn(c).SetHopLimit(p.hops)
	} else {
		err = ipv4.NewConn(c).SetTTL(p.hops)
	}
	if err != nil {
		return pathAnswer{what: PathUnsent, err: err}
	}
	heard, forget := l.expect(pathKey{protoUDP, uint16(c.LocalAddr().(*net.UDPAddr).Port), uint16(port)})
	defer forget()
	at := time.Now()
	if _, err := c.Write(make([]byte, max(p.size-headers(l.to.Is6()), 0))); err != nil {
		return pathAnswer{what: PathUnsent, err: err}
	}
	return waitFor(ctx, at, heard)
}

// connection opens one by itself, since the port it leaves from is to be known before it
// does.
func (l *pathListener) connection(ctx context.Context, p pathPacket) pathAnswer {
	unsent := func(what string, err error) pathAnswer {
		return pathAnswer{what: PathUnsent, err: os.NewSyscallError(what, err)}
	}
	family, level, option := unix.AF_INET, unix.IPPROTO_IP, unix.IP_TTL
	var own, to unix.Sockaddr = &unix.SockaddrInet4{}, &unix.SockaddrInet4{Port: l.port}
	if l.to.Is4() {
		to.(*unix.SockaddrInet4).Addr = l.to.As4()
	} else {
		family, level, option = unix.AF_INET6, unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS
		own, to = &unix.SockaddrInet6{}, &unix.SockaddrInet6{Port: l.port, ZoneId: l.zone, Addr: l.to.As16()}
	}
	fd, err := unix.Socket(family, unix.SOCK_STREAM, 0)
	if err != nil {
		return unsent("socket", err)
	}
	unix.CloseOnExec(fd)
	if err = unix.SetNonblock(fd, true); err == nil {
		if err = unix.SetsockoptInt(fd, level, option, p.hops); err == nil {
			err = unix.Bind(fd, own)
		}
	}
	if err == nil {
		own, err = unix.Getsockname(fd)
	}
	if err != nil {
		_ = unix.Close(fd)
		return unsent("socket", err)
	}
	from := 0
	switch own := own.(type) {
	case *unix.SockaddrInet4:
		from = own.Port
	case *unix.SockaddrInet6:
		from = own.Port
	}
	heard, forget := l.expect(pathKey{protoTCP, uint16(from), uint16(l.port)})
	defer forget()
	at := time.Now()
	if err := unix.Connect(fd, to); err != nil && err != unix.EINPROGRESS && err != unix.ECONNREFUSED {
		_ = unix.Close(fd)
		return unsent("connect", err)
	}
	// The host's own answer comes to the connection's socket.
	f := os.NewFile(uintptr(fd), "probe")
	made := make(chan pathAnswer, 1)
	var watching sync.WaitGroup
	watching.Go(func() {
		raw, err := f.SyscallConn()
		if err != nil {
			return
		}
		_ = raw.Write(func(fd uintptr) bool {
			a, ok := tcpAnswer(int(fd), l.to.WithZone(""))
			if ok && a.what != PathUnsent { // else a router's word, which is heard apart
				made <- a
			}
			return ok
		})
	})
	defer watching.Wait()
	defer f.Close()
	select {
	case a := <-made:
		a.took = time.Since(at)
		return a
	case a := <-heard:
		a.took = time.Since(at)
		return a
	case <-ctx.Done():
		return pathAnswer{}
	}
}

// tcpAnswer is what became of a connection being made, false while that goes on. The error
// of one that was not made is read off its socket once.
func tcpAnswer(fd int, host netip.Addr) (pathAnswer, bool) {
	if _, err := unix.Getpeername(fd); err == nil {
		return pathAnswer{what: PathOpen, from: host}, true
	}
	no, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
	switch {
	case err != nil || no == 0:
		return pathAnswer{}, false
	case unix.Errno(no) == unix.ECONNREFUSED:
		return pathAnswer{what: PathClosed, from: host}, true
	}
	return pathAnswer{what: PathUnsent, err: unix.Errno(no)}, true
}
