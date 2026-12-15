package snmp

import (
	"errors"
	"fmt"
)

// Why a trap port could not be opened, as the Traps tab names it
// (traps.bind.<cause> in the locales) and the journal says it.
const (
	// BindTaken: another program listens on the port.
	BindTaken = "taken"
	// BindPrivileged: Linux keeps ports below 1024 for a process holding
	// CAP_NET_BIND_SERVICE, which the window never asks for.
	BindPrivileged = "privileged"
	// BindReserved: Windows refused the port, which a range it keeps for
	// itself or another program's exclusive use explains.
	BindReserved = "reserved"
)

// BindError says why the trap listener could not open its port, in the terms
// of what to do about it.
//
// Every failure used to be "port N is taken", which sent an operator on Linux —
// where a port below 1024 fails with permission denied — looking for a program
// that did not exist. The cause is read from the system's error (bindCause, per
// platform), and an error it does not know is quoted as it is.
type BindError struct {
	Port  int
	Cause string
	Err   error
}

func (e *BindError) Error() string {
	switch e.Cause {
	case BindTaken:
		return fmt.Sprintf("port %d is taken: another program listens on it", e.Port)
	case BindPrivileged:
		return fmt.Sprintf("port %d is below 1024, which Linux lets only a privileged process open: "+
			"run SnmpLens as the system service, which holds that privilege, or listen on a port from 1024 up",
			e.Port)
	case BindReserved:
		return fmt.Sprintf("Windows refused port %d: it lies in a range Windows reserves, or another program "+
			"holds it for its exclusive use (netsh int ipv4 show excludedportrange protocol=udp lists the ranges)",
			e.Port)
	}
	if e.Err == nil {
		return fmt.Sprintf("port %d could not be opened", e.Port)
	}
	return fmt.Sprintf("port %d could not be opened: %v", e.Port, e.Err)
}

func (e *BindError) Unwrap() error { return e.Err }

// bindFailure describes what Listen returned for port.
func bindFailure(port int, err error) *BindError {
	return &BindError{Port: port, Cause: bindCause(port, err), Err: err}
}

// errNotListening is what TrapListenerBound says with no listener to wait for.
var errNotListening = errors.New("the trap listener is not running")
