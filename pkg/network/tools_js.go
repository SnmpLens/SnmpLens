package network

import (
	"context"
	"errors"
)

// The browser demo's answers: a page sends no datagram.
var (
	ErrNoDNS  = errors.New("a DNS lookup goes out on the network of the computer it runs on, which a web page has no access to: download SnmpLens to look names up")
	ErrNoWake = errors.New("a machine is woken from its own network, which a web page has no access to: download SnmpLens to wake yours")
)

// LookupDNS answers ErrNoDNS in a browser.
func LookupDNS(context.Context, DNSQuery) (DNSAnswer, error) { return DNSAnswer{}, ErrNoDNS }

// Wake answers ErrNoWake in a browser.
func Wake(mac, _ string) ([]string, error) {
	if _, err := ParseMAC(mac); err != nil {
		return nil, err
	}
	return nil, ErrNoWake
}
