//go:build !linux && !darwin && !windows

package dhcp

import (
	"errors"
	"net"
)

func open(Card) (net.PacketConn, error) { return nil, errors.ErrUnsupported }
