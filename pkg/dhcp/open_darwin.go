package dhcp

import (
	"context"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// open hears one card alone. The port is shared with the system's own client.
func open(c Card) (net.PacketConn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var failed error
		err := raw.Control(func(fd uintptr) {
			for _, opt := range []int{unix.SO_REUSEADDR, unix.SO_REUSEPORT} {
				if failed = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, opt, 1); failed != nil {
					return
				}
			}
			failed = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, c.index)
		})
		if err != nil {
			return err
		}
		return failed
	}}
	return lc.ListenPacket(context.Background(), "udp4", ":68")
}
