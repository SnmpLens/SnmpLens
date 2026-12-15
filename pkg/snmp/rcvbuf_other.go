//go:build !unix && !windows

package snmp

import "errors"

// socketReadBuffer cannot be read here.
func socketReadBuffer(uintptr) (int, error) {
	return 0, errors.New("SO_RCVBUF cannot be read on this platform")
}
