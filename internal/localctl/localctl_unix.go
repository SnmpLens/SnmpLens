//go:build linux || darwin

package localctl

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// SocketName is the socket of a channel in the data directory.
func SocketName(as Channel) string { return string(as) + ".sock" }

// maxSocketPath is what a socket's address holds, its closing NUL included, on
// the system that holds the least: 104 bytes on macOS, 108 on Linux.
const maxSocketPath = 104

func socketPath(dir string, as Channel) (string, error) {
	path := filepath.Join(dir, SocketName(as))
	if len(path) >= maxSocketPath {
		return "", fmt.Errorf("%s is too long for a socket's address, which holds %d bytes", path, maxSocketPath-1)
	}
	return path, nil
}

func listen(dir string, as Channel) (net.Listener, error) {
	path, err := socketPath(dir, as)
	if err != nil {
		return nil, err
	}
	// Left by whoever held the directory before. Only ever a socket: anything
	// else under that name is not ours to delete.
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&fs.ModeSocket == 0 {
			return nil, fmt.Errorf("%s is there and is not a socket", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// Closing leaves the file, which the next to listen replaces and which
	// refuses a connection until then. Removed on closing, it could be the
	// next one's by the time it goes.
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return ownListener{l}, nil
}

// ownListener hands on this account's connections and closes the others: the
// socket's mode keeps them out already, but for root and for the instant
// before it is set.
type ownListener struct{ net.Listener }

func (l ownListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if ours(c) {
			return c, nil
		}
		c.Close()
	}
}

// Dial connects to what answers as such for dir.
func Dial(dir string, as Channel, timeout time.Duration) (net.Conn, error) {
	path, err := socketPath(dir, as)
	if err != nil {
		// Too long to have been listened on either.
		return nil, fmt.Errorf("%w: %w", ErrNone, err)
	}
	c, err := net.DialTimeout("unix", path, timeout)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return nil, ErrNone
	}
	if err != nil {
		return nil, err
	}
	if !ours(c) {
		c.Close()
		return nil, ErrNotOurs
	}
	return c, nil
}

// ours says whether the other end runs under this account.
func ours(c net.Conn) bool {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return false
	}
	var uid uint32
	var perr error
	if err := raw.Control(func(fd uintptr) { uid, perr = peerUID(int(fd)) }); err != nil || perr != nil {
		return false
	}
	return uid == uint32(os.Getuid())
}
