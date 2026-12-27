package dhcp

import (
	"context"
	"errors"
	"net"
	"syscall"

	"golang.org/x/sys/windows"
)

// open hears one card alone: on Windows a port of an address hears what is broadcast on the
// card that has it, and what it broadcasts leaves by that card. The port is shared with the
// system's own client.
func open(c Card) (net.PacketConn, error) {
	if !c.Address.IsValid() {
		return nil, errors.New("no IPv4 address on this card")
	}
	lc := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var failed error
		err := raw.Control(func(fd uintptr) {
			failed = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_REUSEADDR, 1)
		})
		if err != nil {
			return err
		}
		return failed
	}}
	return lc.ListenPacket(context.Background(), "udp4", net.JoinHostPort(c.Address.Addr().String(), "68"))
}
