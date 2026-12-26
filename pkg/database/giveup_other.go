//go:build !linux && !js

package database

import (
	"syscall"
	"time"
)

// giveUpAfter: only Linux has it for one connection.
func giveUpAfter(time.Duration) func(network, address string, c syscall.RawConn) error { return nil }
