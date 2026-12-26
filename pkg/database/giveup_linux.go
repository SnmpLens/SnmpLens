package database

import (
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// giveUpAfter closes a connection over which nothing sent was acknowledged for that long:
// keepalives are only sent over one that is silent.
func giveUpAfter(d time.Duration) func(network, address string, c syscall.RawConn) error {
	return func(_, _ string, c syscall.RawConn) error {
		// A Unix socket has no such thing, and needs none.
		return c.Control(func(fd uintptr) {
			_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, int(d.Milliseconds()))
		})
	}
}
