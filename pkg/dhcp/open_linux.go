package dhcp

import (
	"context"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// part says that a card is one of a bridge's, or of several that work as one.
func part(name string) bool {
	_, err := os.Stat("/sys/class/net/" + name + "/master")
	return err == nil
}

// open hears one card alone. The port is shared with the system's own client.
func open(c Card) (net.PacketConn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var failed error
		err := raw.Control(func(fd uintptr) {
			if failed = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); failed == nil {
				failed = unix.BindToDevice(int(fd), c.Name)
			}
		})
		if err != nil {
			return err
		}
		return failed
	}}
	return lc.ListenPacket(context.Background(), "udp4", ":68")
}
