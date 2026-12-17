package ipscan

import (
	"errors"
	"net/netip"
)

// ErrNoNetwork is the browser demo's answer: a page reaches no network of its
// own, and an address it could ask is only one of its simulated devices.
var ErrNoNetwork = errors.New("the IP scanner asks the network of the computer it runs on, which a web page has no access to: download SnmpLens to scan yours")

// System answers ErrNoNetwork in a browser.
func System() (Probes, error) { return nil, ErrNoNetwork }

// LocalPrefix is none in a browser.
func LocalPrefix() (netip.Prefix, bool) { return netip.Prefix{}, false }
