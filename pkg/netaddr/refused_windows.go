package netaddr

import (
	"errors"

	"golang.org/x/sys/windows"
)

// Refused says a TCP connection was reset by the host it was made to:
// WSAECONNREFUSED, which syscall.ECONNREFUSED is not on Windows.
func Refused(err error) bool { return errors.Is(err, windows.WSAECONNREFUSED) }

// Reset says a connection that was made was cut by the other end: WSAECONNRESET, or
// WSAECONNABORTED, which Windows gives whoever was writing when it was.
func Reset(err error) bool {
	return errors.Is(err, windows.WSAECONNRESET) || errors.Is(err, windows.WSAECONNABORTED)
}
