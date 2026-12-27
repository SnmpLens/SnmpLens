package network

import (
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows sends echoes for whoever asks (IcmpSendEcho2Ex and Icmp6SendEcho2, which ping and
// tracert are made of), with a time to live, and says who answered. A datagram or a
// connection has no such way there: what a router says of them reaches nobody without
// rights, but a connection's since Windows 10 2004 by TCP_FAIL_CONNECT_ON_ICMP_ERROR, which
// is left out until somebody has seen it work.

var (
	iphlpapi        = windows.NewLazySystemDLL("iphlpapi.dll")
	icmpCreateFile  = iphlpapi.NewProc("IcmpCreateFile")
	icmp6CreateFile = iphlpapi.NewProc("Icmp6CreateFile")
	icmpCloseHandle = iphlpapi.NewProc("IcmpCloseHandle")
	icmpSendEcho    = iphlpapi.NewProc("IcmpSendEcho2Ex")
	icmp6SendEcho   = iphlpapi.NewProc("Icmp6SendEcho2")
)

// PathOffered is what this computer allows.
func PathOffered() PathOffer { return PathOffer{Over: []string{PathICMP}, Largest: true} }

// pathEchoes are the probes to one address.
type pathEchoes struct {
	to     netip.Addr
	zone   uint32
	handle uintptr
	// calls are those Windows has not come back from.
	calls sync.WaitGroup
}

func openPath(to netip.Addr, over string, _ int) (pathLink, error) {
	if over != PathICMP {
		return nil, errors.New("here a path is followed by ICMP alone")
	}
	zone, err := zoneOf(to)
	if err != nil {
		return nil, err
	}
	create := icmpCreateFile
	if to.Is6() {
		create = icmp6CreateFile
	}
	h, _, err := create.Call()
	if windows.Handle(h) == windows.InvalidHandle {
		return nil, err
	}
	return &pathEchoes{to: to, zone: zone, handle: h}, nil
}

// close lets go of the handle once nothing uses it, without holding anybody up.
func (e *pathEchoes) close() {
	go func() {
		e.calls.Wait()
		_, _, _ = icmpCloseHandle.Call(e.handle)
	}()
}

func (e *pathEchoes) probe(ctx context.Context, p pathPacket) pathAnswer {
	if p.whole && e.to.Is6() {
		// It has no such flag for IPv6, and cuts in pieces itself what is too large.
		return pathAnswer{what: PathUnsent, err: errors.New("an IPv6 echo cannot be kept whole on Windows")}
	}
	done := make(chan pathAnswer, 1)
	e.calls.Go(func() { done <- e.send(p) })
	select {
	case a := <-done:
		return a
	case <-ctx.Done():
		return pathAnswer{} // the call ends by itself, its wait over
	}
}

// send waits for what became of an echo. The time is taken here: Windows gives it in whole
// milliseconds.
func (e *pathEchoes) send(p pathPacket) pathAnswer {
	v6 := e.to.Is6()
	data := make([]byte, max(p.size-headers(v6), 1))
	options := winOptions(p.hops, p.whole, int(unsafe.Sizeof(uintptr(0))))
	// The reply with what was sent, an ICMP error's eight octets and an IO_STATUS_BLOCK.
	reply := make([]byte, len(data)+256)
	at := time.Now()
	var n uintptr
	var err error
	if v6 {
		from, to := sockaddr6(netip.IPv6Unspecified(), 0), sockaddr6(e.to, e.zone)
		n, _, err = icmp6SendEcho.Call(e.handle, 0, 0, 0, uintptr(unsafe.Pointer(&from[0])), uintptr(unsafe.Pointer(&to[0])),
			uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), uintptr(unsafe.Pointer(&options[0])),
			uintptr(unsafe.Pointer(&reply[0])), uintptr(len(reply)), uintptr(p.wait.Milliseconds()))
	} else {
		to := e.to.As4()
		n, _, err = icmpSendEcho.Call(e.handle, 0, 0, 0, 0, uintptr(binary.LittleEndian.Uint32(to[:])),
			uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), uintptr(unsafe.Pointer(&options[0])),
			uintptr(unsafe.Pointer(&reply[0])), uintptr(len(reply)), uintptr(p.wait.Milliseconds()))
	}
	took := time.Since(at)
	said := uint32(0)
	if no, ok := err.(windows.Errno); ok && n == 0 {
		said = uint32(no)
	}
	a := windowsAnswer(v6, reply, said)
	a.took = took
	return a
}

// sockaddr6 is a SOCKADDR_IN6.
func sockaddr6(a netip.Addr, zone uint32) []byte {
	b := make([]byte, 28)
	binary.LittleEndian.PutUint16(b, windows.AF_INET6)
	as := a.As16()
	copy(b[8:], as[:])
	binary.LittleEndian.PutUint32(b[24:], zone)
	return b
}
