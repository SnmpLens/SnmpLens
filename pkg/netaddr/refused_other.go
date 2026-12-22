//go:build !windows

package netaddr

import (
	"errors"
	"syscall"
)

// Refused says the host itself turned a TCP connection or a UDP datagram away:
// it is there, and nothing listens on the port.
func Refused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }
