//go:build !linux

package snmpdiag

import "net"

// hearWay has nothing to do here: a connected socket is told what is heard of the way.
func hearWay(*net.UDPConn) {}
