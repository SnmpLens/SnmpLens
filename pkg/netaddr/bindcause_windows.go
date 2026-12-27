package netaddr

import (
	"errors"

	"golang.org/x/sys/windows"
)

// BindCause reads Winsock's error. Windows has no privileged ports: 162 binds
// without elevation. WSAEACCES on a bind is a port in a range Windows excludes
// (Hyper-V, WSL and winnat reserve them) or one another program opened with
// SO_EXCLUSIVEADDRUSE.
func BindCause(_ int, err error) string {
	switch {
	case errors.Is(err, windows.WSAEADDRINUSE):
		return BindTaken
	case errors.Is(err, windows.WSAEACCES):
		return BindReserved
	}
	return ""
}
