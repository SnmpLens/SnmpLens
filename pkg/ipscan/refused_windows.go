package ipscan

import (
	"errors"

	"golang.org/x/sys/windows"
)

// refused says the host reset the connection: WSAECONNREFUSED, which
// syscall.ECONNREFUSED is not on Windows.
func refused(err error) bool { return errors.Is(err, windows.WSAECONNREFUSED) }
