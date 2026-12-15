package snmp

import (
	"errors"
	"syscall"
)

// bindCause reads Linux's errno. A port below 1024 needs CAP_NET_BIND_SERVICE
// (or a lowered net.ipv4.ip_unprivileged_port_start), and binding one without
// fails with EACCES — permission denied, which reads like anything but a port
// number.
func bindCause(port int, err error) string {
	switch {
	case errors.Is(err, syscall.EADDRINUSE):
		return BindTaken
	case port < 1024 && (errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM)):
		return BindPrivileged
	}
	return ""
}
