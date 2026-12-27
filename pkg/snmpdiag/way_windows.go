package snmpdiag

import (
	"errors"

	"golang.org/x/sys/windows"
)

// noWay says that there is no way to an address: no route, or nobody has it on its network.
func noWay(err error) bool {
	return errors.Is(err, windows.WSAEHOSTUNREACH) || errors.Is(err, windows.WSAENETUNREACH) || errors.Is(err, windows.WSAEHOSTDOWN)
}
