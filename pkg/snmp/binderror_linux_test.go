package snmp

import (
	"errors"
	"testing"
	"time"
)

// Port 162 without the privilege, over a real socket: the case "port is taken"
// used to describe. Skipped where 162 can be bound — as root, with the
// capability, or with net.ipv4.ip_unprivileged_port_start lowered — or is held.
func TestPort162WithoutThePrivilegeSaysSo(t *testing.T) {
	c := NewClient()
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
