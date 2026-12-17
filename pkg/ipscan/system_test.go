//go:build !js

package ipscan

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"testing"
	"time"
)

// The system's connection reads the three answers as they come: accepted,
// refused by the host, and nothing. Over the loopback, so it runs anywhere.
func TestTheSystemsConnectionTellsTheAnswersApart(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	open := l.Addr().(*net.TCPAddr).Port
	// A port taken and let go again is closed, and the loopback refuses it.
	l2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l2.Addr().(*net.TCPAddr).Port
	l2.Close()

	p, err := System()
	if err != nil {
		t.Fatal(err)
	}
	lo := netip.MustParseAddr("127.0.0.1")
	ctx := context.Background()
	if a := p.Connect(ctx, lo, open, time.Second); a != Open {
		t.Errorf("port %d listening: %v", open, a)
	}
	if a := p.Connect(ctx, lo, closed, 2*time.Second); a != Refused {
		t.Errorf("port %d closed: %v", closed, a)
	}
	// A scan of the loopback finds it by its ports, whether or not this
	// system lets echoes be sent.
	rep := Scan(ctx, Request{Addresses: []netip.Addr{lo}, Ports: []int{open, closed}, Timeout: 2 * time.Second}, p, nil, nil)
	if len(rep.Hosts) != 1 || !slices.Equal(rep.Hosts[0].Ports, []int{open}) {
		t.Errorf("the loopback, ports %s: %+v", strconv.Itoa(open), rep)
	}
}
