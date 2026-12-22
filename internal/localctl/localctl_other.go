//go:build !linux && !darwin && !windows

package localctl

import (
	"net"
	"time"
)

func listen(string) (net.Listener, error) { return nil, ErrUnsupported }

// Dial has nothing to connect to here.
func Dial(string, time.Duration) (net.Conn, error) { return nil, ErrNone }
