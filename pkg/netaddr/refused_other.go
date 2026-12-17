//go:build !windows

package netaddr

import (
	"errors"
	"syscall"
)

// Refused says a TCP connection was reset by the host it was made to: the
// host is there, and nothing listens on the port.
func Refused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }
