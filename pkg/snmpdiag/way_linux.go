package snmpdiag

import (
	"net"
	"syscall"
)

// hearRefusals has the socket told all that is heard of the way: without it Linux keeps to
// itself that nobody has the address on its network, or that a router knows no way there,
// and only says that a port is closed.
func hearRefusals(c *net.UDPConn) {
	raw, err := c.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		_ = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_RECVERR, 1)
		_ = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, syscall.IPV6_RECVERR, 1) // refused on one of the other family
	})
}
