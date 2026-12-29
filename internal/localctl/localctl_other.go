//go:build !linux && !darwin && !windows

package localctl

import (
	"net"
	"time"
)

func listen(string, Channel) (net.Listener, error) { return nil, ErrUnsupported }

// Dial has nothing to connect to here.
func Dial(string, Channel, time.Duration) (net.Conn, error) { return nil, ErrNone }
