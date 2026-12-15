//go:build unix

package snmp

import "syscall"

// socketReadBuffer is SO_RCVBUF as getsockopt reports it.
func socketReadBuffer(fd uintptr) (int, error) {
	return syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF)
}
