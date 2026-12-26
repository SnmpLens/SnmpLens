//go:build !windows

package netaddr

import (
	"errors"
	"syscall"
)

// Refused says the host itself turned a TCP connection or a UDP datagram away:
// it is there, and nothing listens on the port.
func Refused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }

// Reset says a connection that was made was cut by the other end.
func Reset(err error) bool { return errors.Is(err, syscall.ECONNRESET) }
