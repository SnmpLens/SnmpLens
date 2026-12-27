//go:build !windows

package snmpdiag

import (
	"errors"
	"syscall"
)

// noWay says that there is no way to an address: no route, or nobody has it on its network.
func noWay(err error) bool {
	return errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTDOWN)
}
