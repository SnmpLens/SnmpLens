package network

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
)

// Wake-on-LAN: a frame holding the machine's MAC sixteen times, which its
// network card watches for while the machine sleeps. Nothing answers one, so
// what can be said is that it was sent, and where.

// ErrNotAMAC is what no card answers to.
var ErrNotAMAC = errors.New("not a MAC address")

// ParseMAC reads a MAC address however equipment writes it: 00:11:22:33:44:55,
// 00-11-22-33-44-55, 0011.2233.4455 or 001122334455.
func ParseMAC(s string) (net.HardwareAddr, error) {
	digits := strings.NewReplacer(":", "", "-", "", ".", "", " ", "").Replace(strings.TrimSpace(s))
	mac, err := hex.DecodeString(digits)
	if err != nil || len(mac) != 6 {
		return nil, fmt.Errorf("%q is %w", s, ErrNotAMAC)
	}
	if mac[0]&1 != 0 || bytes.Equal(mac, make([]byte, 6)) {
		return nil, fmt.Errorf("%q is %w of one machine", s, ErrNotAMAC)
	}
	return mac, nil
}
