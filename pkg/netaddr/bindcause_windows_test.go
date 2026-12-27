package netaddr

import (
	"net"
	"os"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// Winsock's errors, as Go wraps them.
func TestWindowsBindCauses(t *testing.T) {
	for _, c := range []struct {
		errno syscall.Errno
		want  string
	}{
		{windows.WSAEADDRINUSE, BindTaken},
		{windows.WSAEACCES, BindReserved},
		{windows.WSAEADDRNOTAVAIL, ""},
	} {
		err := &net.OpError{Op: "listen", Net: "udp", Err: os.NewSyscallError("bind", c.errno)}
		if got := BindCause(162, err); got != c.want {
			t.Errorf("%v: %q, want %q", c.errno, got, c.want)
		}
	}
}
