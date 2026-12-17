//go:build !windows && !js

package ipscan

import (
	"errors"
	"syscall"
)

// refused says the host reset the connection.
func refused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }
