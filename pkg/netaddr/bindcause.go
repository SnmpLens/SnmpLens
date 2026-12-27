package netaddr

// Why a port could not be opened (BindCause).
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
