package network

import "errors"

// ErrNoWake is the browser demo's answer: a page sends no datagram.
var ErrNoWake = errors.New("a machine is woken from its own network, which a web page has no access to: download SnmpLens to wake yours")

// Wake answers ErrNoWake in a browser.
func Wake(mac, _ string) ([]string, error) {
	if _, err := ParseMAC(mac); err != nil {
		return nil, err
	}
	return nil, ErrNoWake
}
