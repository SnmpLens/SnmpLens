package netaddr

import (
	"net"
	"os"
	"syscall"
	"testing"
)

func listenFailure(errno syscall.Errno) error {
	return &net.OpError{Op: "listen", Net: "udp", Err: os.NewSyscallError("bind", errno)}
}

// Linux's errnos, as Go wraps them.
func TestLinuxBindCauses(t *testing.T) {
	for _, c := range []struct {
		port  int
		errno syscall.Errno
		want  string
	}{
		{162, syscall.EADDRINUSE, BindTaken},
		{1162, syscall.EADDRINUSE, BindTaken},
		{162, syscall.EACCES, BindPrivileged},
		{162, syscall.EPERM, BindPrivileged},
		// Above the privileged range a permission error is something else — a
		// security module, say — and is quoted, not explained wrongly.
		{1162, syscall.EACCES, ""},
		{162, syscall.EADDRNOTAVAIL, ""},
	} {
		if got := BindCause(c.port, listenFailure(c.errno)); got != c.want {
			t.Errorf("port %d, %v: %q, want %q", c.port, c.errno, got, c.want)
		}
	}
}
