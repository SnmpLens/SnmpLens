package snmpdiag

import (
	"errors"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// hearRefusals has the socket told that a port is closed: Go switches that off on every UDP
// socket it makes on Windows (net/fd_windows.go), where one that serves many would otherwise
// be told of each of those who left.
func hearRefusals(c *net.UDPConn) {
	raw, err := c.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		on, got := uint32(1), uint32(0)
		_ = syscall.WSAIoctl(syscall.Handle(fd), syscall.SIO_UDP_CONNRESET, (*byte)(unsafe.Pointer(&on)), uint32(unsafe.Sizeof(on)), nil, 0, &got, nil, 0)
	})
}

// noWay says that there is no way to an address: no route, or nobody has it on its network.
func noWay(err error) bool {
	return errors.Is(err, windows.WSAEHOSTUNREACH) || errors.Is(err, windows.WSAENETUNREACH) || errors.Is(err, windows.WSAEHOSTDOWN)
}
