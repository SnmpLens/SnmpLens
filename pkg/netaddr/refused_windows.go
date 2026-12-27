package netaddr

import (
	"errors"
	"net"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Refused says the host itself turned a TCP connection or a UDP datagram away: it is
// there, and nothing listens on the port. Of the first Windows says WSAECONNREFUSED,
// which syscall.ECONNREFUSED is not there, and of the second WSAECONNRESET, to a socket
// that asked for it (HearRefusals).
func Refused(err error) bool {
	if errors.Is(err, windows.WSAECONNREFUSED) {
		return true
	}
	var op *net.OpError
	return errors.As(err, &op) && strings.HasPrefix(op.Net, "udp") && errors.Is(err, windows.WSAECONNRESET)
}

// Reset says a connection that was made was cut by the other end: WSAECONNRESET, or
// WSAECONNABORTED, which Windows gives whoever was writing when it was.
func Reset(err error) bool {
	return errors.Is(err, windows.WSAECONNRESET) || errors.Is(err, windows.WSAECONNABORTED)
}

// HearRefusals has a UDP socket with a single other end told that nothing listens there:
// Go switches that off on every one it makes on Windows (internal/poll/fd_windows.go),
// where a socket that serves many would otherwise be told of each of those who left.
func HearRefusals(c net.Conn) {
	udp, ok := c.(*net.UDPConn)
	if !ok {
		return
	}
	raw, err := udp.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		on, got := uint32(1), uint32(0)
		_ = syscall.WSAIoctl(syscall.Handle(fd), syscall.SIO_UDP_CONNRESET, (*byte)(unsafe.Pointer(&on)), uint32(unsafe.Sizeof(on)), nil, 0, &got, nil, 0)
	})
}
