package netaddr

import (
	"net"
	"testing"
	"time"

	"SnmpLens/pkg/testport"
)

// On every system, a datagram to a port nobody listens on is told from one that was lost.
func TestAPortNobodyListensOnIsHeard(t *testing.T) {
	c, err := net.Dial("udp", testport.Closed(t, "udp"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	HearRefusals(c)
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte("?")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(make([]byte, 1)); !Refused(err) {
		t.Errorf("heard %v", err)
	}
}
