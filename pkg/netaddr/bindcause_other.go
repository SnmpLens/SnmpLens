//go:build !linux && !windows

package netaddr

import (
	"errors"
	"syscall"
)

// BindCause reads the errno. macOS has let any program bind a port below 1024
// on the wildcard address, which is where our listeners bind, since 10.14: a
// permission error there is not the privileged-port rule, and is quoted as it
// is.
func BindCause(_ int, err error) string {
	if errors.Is(err, syscall.EADDRINUSE) {
		return BindTaken
	}
	return ""
}
