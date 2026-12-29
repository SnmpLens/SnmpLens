// Package localctl is where the supervision running on a data directory — the
// window's own, or `SnmpLens --headless` — answers the other SnmpLens processes
// of the same account: the server an AI agent's program starts (design/mcp.md).
// The system service has a channel of its own (internal/sysvc), which admits
// the accounts an administrator allowed; this one admits the account it runs
// under and nobody else.
//
// It is a Unix socket in the directory, or a named pipe on Windows, whose name
// is drawn from the directory's. What is said over it is internal/remote's.
//
// A window has another one, Window, for what it alone knows: its simulated devices, and
// what it is asked to show. The supervision may be a service's, and then has no window.
package localctl

import (
	"errors"
	"log"

	"SnmpLens/internal/remote"
)

var (
	// ErrNone means that no supervision answers for the directory: none runs,
	// or one from before this channel.
	ErrNone = errors.New("no supervision is running on this data directory")
	// ErrNotOurs means that what answers belongs to another account.
	ErrNotOurs = errors.New("what answers for this data directory runs under another account")
	// ErrUnsupported means that there is no such channel here: in a browser.
	ErrUnsupported = errors.New("no local channel on this system")
)

// Channel is which of the two a process speaks to.
type Channel string

const (
	Engine Channel = "engine"
	Window Channel = "window"
)

// Serve answers for dir with srv until srv is closed. Whoever calls it holds
// the directory (pkg/dirlock), so nobody else answers for it and a socket left
// by a process that died is nobody's.
//
// A channel that cannot be opened is said in the log and costs what would have
// used it: a supervision does not stop for want of being asked about.
func Serve(dir string, as Channel, srv *remote.Server) {
	l, err := listen(dir, as)
	if err != nil {
		if !errors.Is(err, ErrUnsupported) {
			log.Printf("WARNING: an AI agent will not reach the %s of %s: %v", as, dir, err)
		}
		return
	}
	go func() { _ = srv.Serve(l) }()
}
