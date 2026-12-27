package netaddr

import (
	"net"
	"testing"
	"time"
)

// On every system, a datagram to a port nobody listens on is told from one that was lost.
func TestAPortNobodyListensOnIsHeard(t *testing.T) {
	gone, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	at := gone.LocalAddr().String()
	gone.Close()
	c, err := net.Dial("udp", at)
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
