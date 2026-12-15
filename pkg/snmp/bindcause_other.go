//go:build !linux && !windows

package snmp

import (
	"errors"
	"syscall"
)

// bindCause reads the errno. macOS has let any program bind a port below 1024
// on the wildcard address, which is where the listener binds, since 10.14: a
// permission error there is not the privileged-port rule, and is quoted as it
// is.
func bindCause(_ int, err error) string {
	if errors.Is(err, syscall.EADDRINUSE) {
		return BindTaken
	}
	return ""
}
