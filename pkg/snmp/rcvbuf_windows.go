package snmp

import "syscall"

// socketReadBuffer is SO_RCVBUF as getsockopt reports it.
func socketReadBuffer(fd uintptr) (int, error) {
	return syscall.GetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF)
}
