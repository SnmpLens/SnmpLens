package snmp

import (
	"errors"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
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
		if got := bindCause(c.port, listenFailure(c.errno)); got != c.want {
			t.Errorf("port %d, %v: %q, want %q", c.port, c.errno, got, c.want)
		}
	}
}

// Port 162 without the privilege, over a real socket: the case "port is taken"
// used to describe. Skipped where 162 can be bound — as root, with the
// capability, or with net.ipv4.ip_unprivileged_port_start lowered — or is held.
func TestPort162WithoutThePrivilegeSaysSo(t *testing.T) {
	c := newHeadlessClient()
	if _, err := c.StartTrapListener(162, nil); err != nil {
		t.Fatal(err)
	}
	defer c.StopTrapListener()
	err := c.TrapListenerBound(2 * time.Second)
	var be *BindError
	switch {
	case err == nil:
		t.Skip("this process may bind 162")
	case errors.As(err, &be) && be.Cause == BindTaken:
		t.Skip("something on this machine holds 162")
	case !errors.As(err, &be) || be.Cause != BindPrivileged:
		t.Fatalf("binding 162 without the privilege came back as %v", err)
	}
}
