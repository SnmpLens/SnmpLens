//go:build !windows && !linux

package snmpdiag

import "net"

// hearRefusals has nothing to do here: a connected socket is told what is heard of the way.
func hearRefusals(*net.UDPConn) {}
